package kubemask

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/wonderg/kubemask/internal/kube"
)

func TestProjectedReports(t *testing.T) {
	// Decode into the same types as the collector. Keep all identifiers out
	// of the report even when an unknown reason accompanies valid evidence.
	const list = `[
 {"apiVersion":"v1","kind":"Service","metadata":{"name":"private-shop","namespace":"lab"},"spec":{"selector":{"app":"private-cart","tier":"api"},"ports":[{"name":"web","targetPort":"http","protocol":"TCP"},{"targetPort":8081}]}},
 {"apiVersion":"v1","kind":"Pod","metadata":{"name":"private-pod","namespace":"lab","uid":"private-uid","labels":{"app":"private-cart","tier":"api","numeric":"123","empty":""}},"spec":{"containers":[{"ports":[{"name":"http","containerPort":8080}]}]},"status":{"conditions":[{"type":"Ready","status":"False"}],"containerStatuses":[{"ready":false,"state":{"waiting":{"reason":"private-reason"}}}]}},
 {"apiVersion":"discovery.k8s.io/v1","kind":"EndpointSlice","metadata":{"name":"private-endpoints","namespace":"lab","labels":{"kubernetes.io/service-name":"private-shop"}},"ports":[{"name":"web","port":8080}],"endpoints":[{"targetRef":{"kind":"Pod","uid":"private-uid"}}]},
 {"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"private-deploy","namespace":"lab"},"spec":{"replicas":0,"template":{"metadata":{"labels":{"app":"private-cart","tier":"api"}}}}}
 ]`
	for _, tc := range []struct{ name, kind, tier string }{{"matching", "ClusterIP", "api"}, {"near miss", "NodePort", "other"}, {"external", "ExternalName", "api"}, {"selectorless", "LoadBalancer", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			var items []kube.Object
			if err := json.Unmarshal([]byte(list), &items); err != nil {
				t.Fatal(err)
			}
			items[0].Spec.Type = tc.kind
			items[1].Metadata.Labels["tier"] = tc.tier
			if tc.tier == "" {
				items[0].Spec.Selector = nil
			}
			if projectedSnapshot(items) == nil {
				t.Fatal("ordinary collection fell back to YAML")
			}
			r := checkProjection(t, items)
			b, err := json.Marshal(r)
			if err != nil || bytes.Contains(b, []byte("private-")) {
				t.Fatal("private marker in report")
			}
			if tc.name == "matching" && (r.Diagnosis.Regular.Waiting["Other"] != 1 || r.NamedPorts[0].Resolved != 1 || r.EndpointSlices.SelectedTargets != 1 || !r.Templates.AllScaledToZero) {
				t.Fatal("lost evidence")
			}
		})
	}
}

func checkProjection(t *testing.T, items []kube.Object) Report {
	t.Helper()
	r, err := kube.Project(items)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := kube.Project(items)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(plain)
	if err != nil {
		t.Fatal(err)
	}
	got, gotErr := Diagnose(r, "")
	want, wantErr := Diagnose(bytes.NewReader(data), "")
	if !reflect.DeepEqual(got, want) || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) || strings.Contains(fmt.Sprint(gotErr), "private-") {
		t.Fatalf("projection differs from file parser: %v / %v", gotErr, wantErr)
	}
	if rest, err := io.ReadAll(r); err != nil || len(rest) != 0 {
		t.Fatal("inspection left unread bytes")
	}
	return got
}

func TestProjectionFallback(t *testing.T) {
	for name, change := range map[string]func([]kube.Object){
		"version":      func(v []kube.Object) { v[1].APIVersion = "other" },
		"unknown":      func(v []kube.Object) { v[1].Kind = "Unknown" },
		"namespace":    func(v []kube.Object) { v[0].Metadata.Namespace = "bad/ns" },
		"identity":     func(v []kube.Object) { v[1].Metadata.Name = "bad name" },
		"service name": func(v []kube.Object) { v[0].Metadata.Name = "sub.name" },
		"duplicate":    func(v []kube.Object) { v[1] = v[0] },
		"type":         func(v []kube.Object) { v[0].Spec.Type = "private-type" },
		"protocol":     func(v []kube.Object) { v[0].Spec.Ports[0].Protocol = "private-protocol" },
		"selector":     func(v []kube.Object) { v[0].Spec.Selector["app"] = true },
		"selector key": func(v []kube.Object) { v[0].Spec.Selector["bad key"] = "value" },
		"pod value":    func(v []kube.Object) { v[1].Metadata.Labels["app"] = "bad value" },
		"too many keys": func(v []kube.Object) {
			for i := range maxLabels {
				v[1].Metadata.Labels[fmt.Sprint(i)] = "ok"
			}
		},
		"template": func(v []kube.Object) {
			v[1].Kind = "Deployment"
			v[1].APIVersion = "apps/v1"
			v[1].Spec.Template.Metadata.Labels = map[string]string{"app": "bad value"}
		},
		"unexpected selector": func(v []kube.Object) {
			v[1].Spec.Selector = map[string]any{"matchLabels": map[string]string{"app": "checkout"}}
		},
		"non-scalar port": func(v []kube.Object) { v[0].Spec.Ports[0].Target = map[string]any{"nested": "value"} },
		"too many selector keys": func(v []kube.Object) {
			for i := range maxLabels {
				v[0].Spec.Selector[fmt.Sprint(i)] = "ok"
			}
		},
		"nested target": func(v []kube.Object) {
			var value any = "x"
			for range 70 {
				value = []any{value}
			}
			v[1].Spec.Containers[0].Ports[0].Target = value
		},
	} {
		t.Run(name, func(t *testing.T) {
			items := benchmarkNamespace()[:2]
			change(items)
			if projectedSnapshot(items) != nil {
				t.Fatal("unexpected typed shortcut")
			}
			checkProjection(t, items)
		})
	}
}

func TestProjectionLimits(t *testing.T) {
	items := benchmarkNamespace()[:2]
	items[1].Metadata.UID = strings.Repeat("a", maxInput)
	if r := checkProjection(t, items); r.SchemaVersion != "" {
		t.Fatal("oversized projection accepted")
	}
	// All three inclusive bounds still accept the largest supported values.
	items = benchmarkNamespace()
	for len(items) < maxObjects+1 {
		items = append(items, kube.Object{APIVersion: "v1", Kind: "Pod", Metadata: kube.Metadata{Namespace: "lab", Name: fmt.Sprintf("extra-%d", len(items))}})
	}
	for i := range maxLabels - 2 {
		items[0].Spec.Selector[fmt.Sprint(i)] = "v"
	}
	if projectedSnapshot(items[:maxObjects]) == nil {
		t.Fatal("valid object or selector limit rejected")
	}
	if projectedSnapshot(items) != nil {
		t.Fatal("object bound ignored")
	}
	small := items[:2]
	projected, err := kube.Project(small)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(projected)
	if err != nil {
		t.Fatal(err)
	}
	small[1].Metadata.UID += strings.Repeat("x", maxInput-len(data))
	exact, err := kube.Project(small)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(exact, ""); err != nil {
		t.Fatalf("exact byte limit rejected: %v", err)
	}
}

func TestProjectionReaderBoundaries(t *testing.T) {
	input, err := kube.Project(benchmarkNamespace()[:2])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := input.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(input, ""); err == nil {
		t.Fatal("partial collection reused full projection")
	}
	if _, err := Inspect(iotest.ErrReader(io.ErrUnexpectedEOF), ""); err == nil {
		t.Fatal("input read failure ignored")
	}
}

func TestZeroReplicaSetOwnerResolution(t *testing.T) {
	zero := 0
	items := []kube.Object{
		{APIVersion: "v1", Kind: "Service", Metadata: kube.Metadata{Namespace: "lab", Name: "shop"}, Spec: kube.Spec{Selector: map[string]any{"app": "cart", "tier": "api"}}},
		{APIVersion: "v1", Kind: "Pod", Metadata: kube.Metadata{Namespace: "lab", Name: "pod-one", Labels: map[string]string{"app": "cart", "tier": "worker"}, Owners: []kube.Owner{{Controller: true, UID: "rs-uid"}}}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: kube.Metadata{Namespace: "lab", Name: "rs-zero", UID: "rs-uid", Owners: []kube.Owner{{Controller: true, UID: "dep-uid"}}}, Spec: kube.Spec{Replicas: &zero}, Status: kube.Status{Replicas: &zero}},
		{APIVersion: "apps/v1", Kind: "Deployment", Metadata: kube.Metadata{Namespace: "lab", Name: "dep-one", UID: "dep-uid"}},
	}
	input, err := kube.Project(items)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Inspect(input, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Candidates.NearestGroups != 1 || len(r.Candidates.Groups) != 1 || r.Candidates.Groups[0].Controllers != 1 || r.Candidates.Groups[0].Unresolved != 0 {
		t.Fatalf("expected Pod owner to resolve through zero-replica ReplicaSet: %+v", r.Candidates)
	}
}
