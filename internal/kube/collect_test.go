package kube

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollect(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
[ "$1" = --context=lab ] && [ "$2" = --namespace=sample ] && [ "$4" = get ] || exit 1
case "$5" in
 service)
 [ "$8" = cart ] || exit 1
 echo '{"kind":"Service","apiVersion":"v1","metadata":{"namespace":"sample","name":"cart"},"spec":{"selector":{"key":"val"}}}'
 ;;
 pods)
 case "$MODE" in
 denied) echo private-marker >&2; exit 1;;
 partial) echo '{"kind":"List","metadata":{"continue":"private-marker"},"items":[]}';exit;;
 esac
 echo '{"kind":"List","items":[{"kind":"Pod","apiVersion":"v1","metadata":{"namespace":"sample","name":"one","annotations":{"demo":"private-marker"}},"spec":{"containers":[{"image":"private-marker"}]}}]}'
 ;;
 deployments.apps|daemonsets.apps|statefulsets.apps|replicasets.apps|endpointslices.discovery.k8s.io)
 [ "$MODE" != optional ] || exit 1
 echo '{"kind":"List","items":[]}' ;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, mode := range []string{"ok", "denied", "partial", "optional"} {
		t.Setenv("MODE", mode)
		r, err := Collect(t.Context(), "lab", "sample/cart", CollectOptions{Workloads: true, Endpoints: true})
		if mode == "denied" || mode == "partial" {
			if err == nil || strings.Contains(err.Error(), "private-marker") {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(r.Input)
		if strings.Contains(string(data), "private-marker") {
			t.Fatal("unrelated field retained")
		}
		if mode == "optional" && (r.Templates != "unavailable" || r.Slices != "unavailable") {
			t.Fatal(r)
		}
		if mode == "ok" && (r.Templates != "observed" || r.Slices != "no_slices") {
			t.Fatal(r)
		}
	}
}

func intPtr(v int) *int { return &v }

func TestDropEmptyReplicaSets(t *testing.T) {
	objects := []Object{
		{APIVersion: "v1", Kind: "Service", Metadata: Metadata{Namespace: "lab", Name: "private-svc"}},
		{APIVersion: "v1", Kind: "Pod", Metadata: Metadata{Namespace: "lab", Name: "private-pod", Owners: []Owner{{Controller: true, UID: "rs-owned"}}}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "rs-empty", UID: "rs-empty"}, Spec: Spec{Replicas: intPtr(0)}, Status: Status{Replicas: intPtr(0)}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "rs-owned", UID: "rs-owned", Owners: []Owner{{Controller: true, UID: "dep-uid"}}}, Spec: Spec{Replicas: intPtr(0)}, Status: Status{Replicas: intPtr(0)}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "rs-unknown-spec", UID: "rs-unknown-spec"}, Status: Status{Replicas: intPtr(0)}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "rs-unknown-status", UID: "rs-unknown-status"}, Spec: Spec{Replicas: intPtr(0)}},
		{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "rs-active", UID: "rs-active"}, Spec: Spec{Replicas: intPtr(0)}, Status: Status{Replicas: intPtr(1)}},
	}
	kept := dropEmptyReplicaSets(objects)
	byName := make(map[string]Object, len(kept))
	for _, o := range kept {
		byName[o.Metadata.Name] = o
	}
	if _, ok := byName["rs-empty"]; ok {
		t.Fatal("expected unreferenced empty ReplicaSet to be dropped")
	}
	for _, want := range []string{"private-svc", "private-pod", "rs-owned", "rs-unknown-spec", "rs-unknown-status", "rs-active"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("expected %s to be kept", want)
		}
	}
	if owners := byName["rs-owned"].Metadata.Owners; len(owners) != 1 || !owners[0].Controller || owners[0].UID != "dep-uid" {
		t.Fatalf("lost owner reference on kept ReplicaSet: %+v", owners)
	}
}

func TestProjectCollectedLimits(t *testing.T) {
	baseSvc := func() Object {
		return Object{APIVersion: "v1", Kind: "Service", Metadata: Metadata{Namespace: "lab", Name: "private-svc"}, Spec: Spec{Selector: map[string]any{"private-key": "private-val"}}}
	}
	addPods := func(dst []Object, n int) []Object {
		for i := range n {
			dst = append(dst, Object{APIVersion: "v1", Kind: "Pod", Metadata: Metadata{Namespace: "lab", Name: fmt.Sprintf("private-pod-%d", i), Labels: map[string]string{"private-key": "private-val"}}})
		}
		return dst
	}
	addRS := func(dst []Object, n, replicas int) []Object {
		for i := range n {
			dst = append(dst, Object{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: fmt.Sprintf("private-rs-%d", i)}, Spec: Spec{Replicas: intPtr(replicas)}, Status: Status{Replicas: intPtr(replicas)}})
		}
		return dst
	}
	checkErr := func(t *testing.T, err error, want []string, forbid []string) {
		t.Helper()
		if err == nil {
			t.Fatal("expected limit error")
		}
		msg := err.Error()
		for _, s := range want {
			if !strings.Contains(msg, s) {
				t.Fatalf("error %q missing %q", msg, s)
			}
		}
		for _, s := range forbid {
			if strings.Contains(msg, s) {
				t.Fatalf("error %q unexpectedly contains %q", msg, s)
			}
		}
	}

	t.Run("1100 pods", func(t *testing.T) {
		_, err := projectCollected(addPods([]Object{baseSvc()}, 1100), false)
		checkErr(t, err, []string{"1024 objects", "1101 retained", "Pod=1100", "Service=1"}, []string{"private-", "--workloads"})
	})
	t.Run("1100 objects with workloads", func(t *testing.T) {
		objects := addRS(addPods([]Object{baseSvc()}, 99), 1000, 1)
		_, err := projectCollected(objects, true)
		checkErr(t, err, []string{"1024 objects", "1100 retained", "Pod=99", "ReplicaSet=1000", "Service=1", "Retry without --workloads"}, []string{"private-"})
	})
	t.Run("removing workloads fixes the count but not the byte limit", func(t *testing.T) {
		base := addPods([]Object{baseSvc()}, maxProjectedObjects-1)
		labels := make(map[string]string)
		for i := range 60 {
			labels[fmt.Sprintf("private-key-%d", i)] = strings.Repeat("a", 60)
		}
		for i := 1; i < len(base); i++ {
			base[i].Metadata.Labels = labels
		}
		_, err := projectCollected(base, false)
		checkErr(t, err, []string{"4 MiB"}, []string{"private-", "--workloads"})
		_, err = projectCollected(addRS(base, 1, 1), true)
		checkErr(t, err, []string{"1024 objects", "ReplicaSet=1"}, []string{"private-", "--workloads"})
	})
	t.Run("empty ReplicaSets filtered under limit", func(t *testing.T) {
		r, err := projectCollected(addRS([]Object{baseSvc()}, 1100, 0), true)
		if err != nil {
			t.Fatalf("expected empty ReplicaSets to be filtered under limit, got %v", err)
		}
		if _, err := io.ReadAll(r); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("4 MiB limit with workloads", func(t *testing.T) {
		objects := []Object{
			baseSvc(),
			{APIVersion: "apps/v1", Kind: "ReplicaSet", Metadata: Metadata{Namespace: "lab", Name: "private-rs", UID: strings.Repeat("a", maxProjectedBytes)}, Spec: Spec{Replicas: intPtr(1)}, Status: Status{Replicas: intPtr(1)}},
		}
		_, err := projectCollected(objects, true)
		checkErr(t, err, []string{"4 MiB", "ReplicaSet=1", "Service=1", "Retry without --workloads"}, []string{"private-"})
	})
}
