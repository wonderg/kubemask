package kubemask

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const objects = `apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Service
    metadata: {namespace: lab, name: private-shop}
    spec:
      selector: {app: private-cart, tier: api}
      ports: [{name: web, targetPort: http}]
  - apiVersion: v1
    kind: Pod
    metadata: {namespace: lab, name: private-cart, labels: {app: private-cart, tier: worker}, uid: private-id}
    spec:
      containers: [{ports: [{name: http, containerPort: 8080}]}]
    status:
      conditions: [{type: Ready, status: "True"}]
  - apiVersion: apps/v1
    kind: Deployment
    metadata: {namespace: lab, name: private-controller}
    spec:
      replicas: 0
      template:
        metadata: {labels: {app: private-cart, tier: api}}
  - apiVersion: discovery.k8s.io/v1
    kind: EndpointSlice
    metadata: {namespace: lab, name: private-slice, labels: {kubernetes.io/service-name: private-shop}}
    addressType: IPv4
    ports: [{name: web, port: 8080}]
    endpoints:
      - conditions: {ready: false, serving: true, terminating: true}
        targetRef: {kind: Pod, uid: private-id}
        addresses: [private-address]
`

func TestListInspection(t *testing.T) {
	r, err := Inspect(strings.NewReader(objects), "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Selection.Status != "zero_matches" || r.Candidates.OneValue != 1 || !r.Templates.AllScaledToZero || r.EndpointSlices.Unready != 1 || r.EndpointSlices.Terminating != 1 {
		t.Fatalf("%+v", r)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "private-") {
		t.Fatal("leaked internal data")
	}
	if _, err := Reproduce(strings.NewReader(objects), Options{}); err != nil {
		t.Fatal(err)
	}
	good := strings.Replace(objects, "tier: worker", "tier: api", 1)
	r, err = Inspect(strings.NewReader(good), "")
	if err != nil || r.Selection.Ready != 1 || len(r.NamedPorts) != 1 || r.NamedPorts[0].Resolved != 1 || r.NamedPorts[0].SlicePorts != 1 || r.EndpointSlices.SelectedTargets != 1 {
		t.Fatal(err, r)
	}
	if _, err := Reproduce(strings.NewReader(good), Options{}); err == nil {
		t.Fatal("matching Pod accepted")
	}
}

func TestTypedListsAndBoundaries(t *testing.T) {
	const service = `{"kind":"ServiceList","apiVersion":"v1","items":[{"metadata":{"namespace":"lab","name":"shop"},"spec":{"selector":{"app":"cart"}}}]}`
	const pod = `{"metadata":{"namespace":"lab","name":"p","labels":{"app":"shop"}}}`
	const pods = `{"kind":"PodList","apiVersion":"v1","items":[` + pod + `]}`
	input := service + "\n---\n" + pods
	if _, err := Reproduce(strings.NewReader(input), Options{}); err != nil {
		t.Fatal(err)
	}
	if r, err := Inspect(strings.NewReader(input), ""); err != nil || r.Reproduction != "available" {
		t.Fatal(err, r)
	}
	last := strings.Replace(input, pod, pod+","+strings.Replace(strings.Replace(pod, `"p"`, `"p2"`, 1), `"shop"`, `"cart"`, 1), 1)
	if r, err := Inspect(strings.NewReader(last), ""); err != nil || r.Selection.Matched != 1 {
		t.Fatal(err, r)
	}
	for _, bad := range []string{
		input + "\n---\n" + pods,
		strings.Replace(input, pod, service, 1),
		strings.Replace(input, pod, `{"kind":"Service","metadata":{"name":"x","namespace":"lab"}}`, 1),
		strings.Replace(input, pod, `{"apiVersion":"other","metadata":{"name":"x","namespace":"lab"}}`, 1),
		strings.Replace(input, `"items"`, `"metadata":{"continue":"private-page"},"items"`, 1),
		`{"apiVersion":"v1","kind":"List","items":[` + service + `]}`,
		`{"apiVersion":"v1","kind":"List","items":[` + strings.Repeat(`{"apiVersion":"v1","kind":"ConfigMap"},`, 1024) + `{"apiVersion":"v1","kind":"Pod"}]}`,
	} {
		if _, err := Inspect(strings.NewReader(bad), ""); err == nil || strings.Contains(err.Error(), "private-page") {
			t.Fatalf("expected private rejection: %v", err)
		}
	}
}

func TestExplicitChanges(t *testing.T) {
	for _, tc := range []struct {
		labels string
		policy Changes
		count  int
	}{
		{"app: private-cart", Changes{IncludeMissing: true}, 1},
		{"app: other, tier: worker", Changes{MaxChanges: 2}, 2},
		{"app: other", Changes{IncludeMissing: true, MaxChanges: 2}, 2},
	} {
		input := strings.Replace(objects, "app: private-cart, tier: worker", tc.labels, 1)
		if _, err := Reproduce(strings.NewReader(input), Options{}); err == nil {
			t.Fatal("relaxed default")
		}
		if tc.count > 1 {
			if _, err := ReproduceWith(strings.NewReader(input), Options{}, tc.policy); err == nil {
				t.Fatal("multiple changes without explicit Pod")
			}
		}
		pair, err := ReproduceWith(strings.NewReader(input), Options{Pod: "lab/private-cart"}, tc.policy)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(pair.Mismatch+pair.Control+pair.Explanation(), "private-") {
			t.Fatal("private marker")
		}
		r, err := Inspect(strings.NewReader(pair.Mismatch), "")
		if err != nil || r.Candidates.Nearest != tc.count || (tc.policy.IncludeMissing && r.Candidates.Groups[0].Missing != 1) {
			t.Fatal(err, r)
		}
		r, err = Inspect(strings.NewReader(pair.Control), "")
		if err != nil || r.Selection.Matched != 1 {
			t.Fatal(err, r)
		}
	}
}

func TestWorkloadsGroupsAndSlices(t *testing.T) {
	input := objects + `  - apiVersion: v1
    kind: Pod
    metadata: {namespace: lab, name: other, labels: {app: private-cart, tier: worker}, ownerReferences: [{controller: true, uid: rs-id}]}
  - apiVersion: apps/v1
    kind: ReplicaSet
    metadata: {namespace: lab, name: rs, uid: rs-id, ownerReferences: [{controller: true, uid: deploy-id}]}
  - apiVersion: apps/v1
    kind: StatefulSet
    metadata: {namespace: lab, name: store}
    spec:
      template:
        metadata: {labels: {app: private-cart, tier: api}}
  - apiVersion: apps/v1
    kind: DaemonSet
    metadata: {namespace: lab, name: agents}
    spec:
      template:
        metadata: {labels: {app: private-cart, tier: api}}
    status: {desiredNumberScheduled: 3}
  - apiVersion: discovery.k8s.io/v1
    kind: EndpointSlice
    metadata: {namespace: lab, name: other, labels: {kubernetes.io/service-name: private-shop}}
    endpoints: [{targetRef: {kind: Pod, uid: private-id}}]
    addressType: IPv6
`
	input = strings.Replace(input, "uid: private-id}", "uid: private-id, ownerReferences: [{controller: true, uid: deploy-id}]}", 1)
	r, err := Inspect(strings.NewReader(input), "")
	if err != nil || r.Reproduction != "ambiguous" || len(r.Candidates.Groups) != 1 || r.Candidates.Groups[0].Controllers != 1 || r.Candidates.Ties != 2 {
		t.Fatal(err, r)
	}
	if r.Templates.AllScaledToZero || r.Templates.Matching != 3 || r.Templates.UnknownReplicas != 1 || *r.Templates.DaemonDesired != 3 || r.EndpointSlices.Status != "unknown" {
		t.Fatal(r)
	}
	r, err = Inspect(strings.NewReader(strings.ReplaceAll(input, "tier: worker", "tier: api")), "")
	if err != nil || r.EndpointSlices.SelectedTargets != 1 || r.NamedPorts[0].Unknown != 1 || r.Selection.Unknown != 1 {
		t.Fatal(err, r)
	}
}

func TestNamedTargetResolution(t *testing.T) {
	data := strings.Replace(objects, "tier: worker", "tier: api", 1)
	for _, tc := range []struct {
		replace  string
		resolved int
	}{
		{"containers: [{}]", 0},
		{"containers: [{}]\n      initContainers: [{restartPolicy: Always, ports: [{name: http, containerPort: 8080}]}]", 1},
		{"containers: [{}]\n      initContainers: [{ports: [{name: http, containerPort: 8080}]}]", 0},
		{"containers: [{ports: [{name: http, protocol: UDP, containerPort: 8080}]}]", 0},
	} {
		r, err := Inspect(strings.NewReader(strings.Replace(data, "containers: [{ports: [{name: http, containerPort: 8080}]}]", tc.replace, 1)), "")
		if err != nil || r.NamedPorts[0].Resolved != tc.resolved || r.NamedPorts[0].Missing != 1-tc.resolved {
			t.Fatal(err, r)
		}
	}
}

func TestOnlyKeyMissingWithEmptyExpectedValue(t *testing.T) {
	input := `apiVersion: v1
kind: Service
metadata: {name: shop, namespace: lab}
spec: {selector: {k: ""}}
---
apiVersion: v1
kind: Pod
metadata: {name: demo, namespace: lab}
`
	pair, err := ReproduceWith(strings.NewReader(input), Options{}, Changes{IncludeMissing: true})
	if err != nil || !strings.Contains(pair.Decode(pair.Explanation()), `lacks k, but the selector requires k=""`) {
		t.Fatal(err)
	}
}

func TestInspectionStates(t *testing.T) {
	for _, tc := range []struct{ spec, status string }{
		{"type: ExternalName", "external_name"},
		{"selector: {}", "selectorless"},
		{"selector: {k: v}", "zero_matches"},
	} {
		r, err := Inspect(strings.NewReader("apiVersion: v1\nkind: Service\nmetadata: {name: shop, namespace: lab}\nspec: {"+tc.spec+"}"), "")
		if err != nil || r.Selection.Status != tc.status || r.Templates.Status != "not_supplied" || r.EndpointSlices.Status != "not_supplied" {
			t.Fatal(err, r)
		}
	}
}

func TestAmbiguousGroupsAndOwners(t *testing.T) {
	r, err := Inspect(strings.NewReader(objects+`  - apiVersion: v1
    kind: Pod
    metadata: {namespace: lab, name: second, labels: {app: private-cart}, ownerReferences: [{controller: true, uid: private-absent}]}
`), "")
	if err != nil || r.Candidates.NearestGroups != 2 || r.Candidates.Ties != 2 {
		t.Fatal(err, r)
	}
	unknown := 0
	for _, g := range r.Candidates.Groups {
		unknown += g.Unresolved
	}
	if unknown != 2 {
		t.Fatal(r.Candidates)
	}
}

func TestPartialNamedTarget(t *testing.T) {
	data := strings.Replace(objects, "tier: worker", "tier: api", 1) + `  - apiVersion: v1
    kind: Pod
    metadata: {namespace: lab, name: second, labels: {app: private-cart, tier: api}}
    spec:
      containers: [{ports: [{name: http, protocol: UDP, containerPort: 8080}]}]
    status:
      conditions: [{type: Ready, status: "False"}]
`
	r, err := Inspect(strings.NewReader(data), "")
	if err != nil || r.Selection.Unready != 1 || r.NamedPorts[0].Protocol != "TCP" || r.NamedPorts[0].Missing != 1 || r.NamedPorts[0].Resolved != 1 {
		t.Fatal(err, r)
	}
	if _, err := Inspect(strings.NewReader(strings.Replace(data, "targetPort: http", "targetPort: http, protocol: private-text", 1)), ""); err == nil || strings.Contains(err.Error(), "private-text") {
		t.Fatal("untrusted protocol")
	}
}

func TestTwoEditsAreBothRequired(t *testing.T) {
	input := strings.Replace(objects, "app: private-cart, tier: worker", "app: other, tier: worker", 1)
	pair, err := ReproduceWith(strings.NewReader(input), Options{Pod: "lab/private-cart"}, Changes{MaxChanges: 2})
	if err != nil {
		t.Fatal(err)
	}
	s, err := readSnapshot(strings.NewReader(pair.Mismatch))
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.analyze("")
	if err != nil || len(a.alternatives) != 1 {
		t.Fatal(err)
	}
	d := a.alternatives[0]
	if len(d.keys) != 2 {
		t.Fatal("expected two distinct changes")
	}
	for _, key := range d.keys {
		before := d.pod.fields[key]
		d.pod.fields[key] = d.service.fields[key]
		if matches(d.service.fields, d.pod.fields) {
			t.Fatal("a single edit unexpectedly fixed the mismatch")
		}
		d.pod.fields[key] = before
	}
}

func TestNamespaceOption(t *testing.T) {
	noNS := `apiVersion: v1
kind: Service
metadata:
  name: shop
spec:
  selector: {app: cart, tier: api}
---
apiVersion: v1
kind: Pod
metadata:
  name: cart-1
  labels: {app: cart, tier: worker}
`
	if _, err := Inspect(strings.NewReader(noNS), ""); err == nil || !errors.Is(err, errIdentity) {
		t.Fatalf("expected errIdentity without Namespace, got %v", err)
	}
	if _, err := Reproduce(strings.NewReader(noNS), Options{}); err == nil || !errors.Is(err, errIdentity) {
		t.Fatalf("expected errIdentity from Reproduce without Namespace, got %v", err)
	}

	r, err := InspectWith(strings.NewReader(noNS), Options{Namespace: "lab"})
	if err != nil || r.Selection.Status != "zero_matches" || r.Selection.PodsExamined != 1 || r.Reproduction != "available" {
		t.Fatalf("InspectWith missing ns: err=%v report=%+v", err, r)
	}
	dr, err := DiagnoseWith(strings.NewReader(noNS), Options{Namespace: "lab"})
	if err != nil || dr.Diagnosis == nil {
		t.Fatalf("DiagnoseWith missing ns: err=%v diagnosis=%v", err, dr.Diagnosis)
	}
	x, err := Reproduce(strings.NewReader(noNS), Options{Namespace: "lab"})
	if err != nil || !strings.Contains(x.Decode(x.Explanation()), "in lab ") {
		t.Fatalf("Reproduce missing ns: err=%v explanation=%q", err, x.Decode(x.Explanation()))
	}

	emptyNS := strings.Replace(noNS, "name: shop", "name: shop\n  namespace: \"\"", 1)
	if r, err := InspectWith(strings.NewReader(emptyNS), Options{Namespace: "lab"}); err != nil || r.Selection.PodsExamined != 1 {
		t.Fatalf("empty namespace should be filled: err=%v report=%+v", err, r)
	}

	matchingNS := strings.ReplaceAll(noNS, "metadata:\n", "metadata:\n  namespace: lab\n")
	if r, err := InspectWith(strings.NewReader(matchingNS), Options{Namespace: "lab"}); err != nil || r.Selection.PodsExamined != 1 {
		t.Fatalf("matching namespace should pass: err=%v report=%+v", err, r)
	}

	conflictNS := strings.Replace(noNS, "name: cart-1", "name: cart-1\n  namespace: other-ns", 1)
	if _, err := InspectWith(strings.NewReader(conflictNS), Options{Namespace: "lab"}); err == nil || !errors.Is(err, errNSConflict) || strings.Contains(err.Error(), "other-ns") {
		t.Fatalf("expected errNSConflict without leaking namespace, got %v", err)
	}

	nonStringNS := strings.Replace(noNS, "name: shop", "name: shop\n  namespace: 123", 1)
	if _, err := InspectWith(strings.NewReader(nonStringNS), Options{Namespace: "lab"}); err == nil || !errors.Is(err, errIdentity) {
		t.Fatalf("expected errIdentity for non-string namespace, got %v", err)
	}

	for _, bad := range []string{"BAD", "a.b", strings.Repeat("a", 64)} {
		if _, err := InspectWith(strings.NewReader(noNS), Options{Namespace: bad}); err == nil || !errors.Is(err, errNamespace) || strings.Contains(err.Error(), bad) {
			t.Fatalf("bad namespace %q: got %v", bad, err)
		}
	}

	typedList := `apiVersion: v1
kind: Service
metadata:
  name: shop
spec:
  selector: {app: cart, tier: api}
---
apiVersion: v1
kind: PodList
items:
  - metadata:
      name: cart-1
      labels: {app: cart, tier: worker}
      ownerReferences: [{uid: rs-1, controller: true}]
---
apiVersion: apps/v1
kind: ReplicaSet
metadata:
  name: cart-rs
  uid: rs-1
`
	lr, err := InspectWith(strings.NewReader(typedList), Options{Namespace: "lab"})
	if err != nil || lr.Selection.PodsExamined != 1 || len(lr.Candidates.Groups) != 1 || lr.Candidates.Groups[0].Controllers != 1 {
		t.Fatalf("typed list with controller: err=%v report=%+v", err, lr)
	}
}
