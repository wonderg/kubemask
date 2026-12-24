package kubemask

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func sample(t *testing.T) string {
	t.Helper()
	buf, err := os.ReadFile("../../examples/input.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(buf)
}

func TestRoundTrip(t *testing.T) {
	data := sample(t) + "\n---\napiVersion: v1\nkind: Secret\nmetadata: {name: hidden}\nstringData: {x: synthetic-private-marker}\n"
	x, err := Reproduce(strings.NewReader(data), Options{})
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	// Check numeric ports outside the random IDs.
	visible := regexp.MustCompile(`(service|ns|pod|key|value)-[0-9a-f]{12}\b`).ReplaceAllString(string(public)+x.Explanation(), "alias")
	for _, marker := range []string{"payments-api", "checkout-prod", "payments", "7d9c6f84b5", "release", "sandbox", "demo-team", "registry.", "demo-customer", "EXAMPLE_CUSTOMER", "8443", "9443", "synthetic-private-marker", "hidden", "Fictional input", "region"} {
		if strings.Contains(visible, marker) {
			t.Errorf("original marker %q present", marker)
		}
	}
	want := "Service payments-api in checkout-prod selects no supplied Pods. Pod payments-v2-7d9c6f84b5-k8m2p has release=payments-v2, but the selector requires release=payments-v1. The control changes only this Pod label."
	if got := x.Decode(x.Explanation()); got != want {
		t.Fatalf("decoded %q", got)
	}
	if !strings.Contains(x.Mismatch, "example.invalid/placeholder:v1") {
		t.Fatal("missing placeholder")
	}
	bad, good := strings.Split(x.Mismatch, "\n"), strings.Split(x.Control, "\n")
	if len(bad) != len(good) {
		t.Fatal("different sizes")
	}
	changes := 0
	for i, line := range bad {
		if good[i] != line {
			changes++
		}
	}
	if changes != 1 {
		t.Errorf("%d lines changed", changes)
	}
	other, err := Reproduce(strings.NewReader(data), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if other.Decode(x.Explanation()) != x.Explanation() {
		t.Fatal("mapping shared across invocations")
	}
}

func TestDecodeIsSinglePassAndTokenBounded(t *testing.T) {
	decode := decoder(map[string]string{"key-1": "key-2", "key-2": "a.b/key"})
	if got := decode("key-1=key-2. key-11 _key-1 not-key-1 key-1-extra ékey-1"); got != "key-2=a.b/key. key-11 _key-1 not-key-1 key-1-extra ékey-1" {
		t.Fatal(got)
	}
}

func TestSelectionBoundaries(t *testing.T) {
	data := sample(t)
	change := func(old, newValue string) string { return strings.Replace(data, old, newValue, 1) }
	for _, tc := range []struct {
		name, in string
		opts     Options
	}{
		{"matching", change("release: payments-v2", "release: payments-v1"), Options{}},
		{"another match even with explicit pod", change("namespace: sandbox", "namespace: checkout-prod"), Options{Pod: "checkout-prod/payments-v2-7d9c6f84b5-k8m2p"}},
		{"two differences", change("app: payments", "app: fruit"), Options{}},
		{"key missing", change("release: payments-v2", "layer: payments-v2"), Options{}},
		{"missing is not empty", strings.ReplaceAll(change("release: payments-v2", "layer: payments-v2"), "release: payments-v1", "release: \"\""), Options{}},
		{"namespace mismatch", change("namespace: checkout-prod", "namespace: other"), Options{Pod: "checkout-prod/payments-v2-7d9c6f84b5-k8m2p"}},
		{"namespace absent", change("namespace: checkout-prod", ""), Options{}},
		{"no selector", change("selector:", "somethingElse:"), Options{}},
		{"empty selector", change("selector:\n    app: payments\n    release: payments-v1", "selector: {}"), Options{}},
		{"external name", change("selector:", "type: ExternalName\n  selector:"), Options{}},
		{"ambiguous", change("namespace: sandbox", "namespace: checkout-prod") + "\n---\n" + strings.Replace(strings.Split(data, "---")[1], "payments-v2-7d9c6f84b5-k8m2p", "candidate", 1), Options{}},
		{"duplicate identity", data + "\n---\n" + data, Options{}},
		{"duplicate YAML key", change("release: payments-v2", "release: payments-v2\n    release: other"), Options{}},
		{"anchor", change("release: payments-v2", "release: &id payments-v2"), Options{}},
		{"boolean", change("release: payments-v2", "release: on"), Options{}},
		{"number", change("release: payments-v2", "release: 123"), Options{}},
		{"invalid value", change("release: payments-v2", "release: private /data"), Options{}},
		{"invalid service", data, Options{Service: "wrong/name"}},
		{"bad yaml", "private-marker: [", Options{}},
		{"unrendered", change("release: payments-v2", "release: {{.Values.release}}"), Options{}},
		{"too large", strings.Repeat("x", maxInput+1), Options{}},
		{"too many documents", strings.Repeat("---\n", maxObjects+2), Options{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x, err := Reproduce(strings.NewReader(tc.in), tc.opts)
			if err == nil || x.Mismatch != "" || x.Control != "" {
				t.Fatal("expected rejection")
			}
			for _, s := range []string{"checkout-prod", "payments", "private-marker", "/data"} {
				if strings.Contains(err.Error(), s) {
					t.Fatalf("private value in error: %v", err)
				}
			}
		})
	}
}

func TestReplicaSelection(t *testing.T) {
	const svc = `apiVersion: v1
kind: Service
metadata: {namespace: lab, name: payments}
spec: {selector: {app: payments, release: payments-v1}}
`
	pod := func(name, labels string) string {
		return fmt.Sprintf(`---
apiVersion: v1
kind: Pod
metadata: {namespace: lab, name: %s, labels: {app: payments%s}}
`, name, labels)
	}
	a := pod("payments-a", ", release: payments-v2")
	b := pod("payments-b", ", release: payments-v2")
	c := pod("payments-c", ", release: payments-v2, zone: east")
	missing := pod("missing-b", "") + pod("missing-a", "")
	for _, tc := range []struct {
		name, pods, status string
		includeMissing     bool
		wantPod            string
		count              int
	}{
		{"two", b + a, "available", false, "payments-a", 2},
		{"reversed", a + b, "available", false, "payments-a", 2},
		{"extra label", c + b + a, "available", false, "payments-a", 3},
		{"two values", b + a + pod("other", ", release: payments-v3"), "ambiguous", false, "", 0},
		{"missing by default", missing, "no_candidate", false, "", 0},
		{"missing allowed", missing, "no_candidate", true, "missing-a", 2},
		{"only values eligible", b + missing + a, "available", false, "payments-a", 2},
		{"missing and empty", missing + pod("empty", `, release: ""`), "available", true, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := svc + tc.pods
			r, err := Inspect(strings.NewReader(input), "")
			if err != nil || r.Reproduction != tc.status {
				t.Fatalf("default reproduction = %q, %v, want %q", r.Reproduction, err, tc.status)
			}
			x, err := ReproduceWith(strings.NewReader(input), Options{}, Changes{IncludeMissing: tc.includeMissing})
			if tc.wantPod == "" {
				if err == nil || tc.status != "no_candidate" && !strings.Contains(err.Error(), "--pod") {
					t.Fatal("expected no selection", err)
				}
				return
			}
			if err != nil || x.RepresentedPods() != tc.count || !strings.Contains(x.Decode(x.Explanation()), "Pod "+tc.wantPod+" ") {
				t.Fatal("wrong representative", err)
			}
		})
	}
	if _, err := ReproduceWith(strings.NewReader(svc+a+b), Options{}, Changes{MaxChanges: 2}); err == nil {
		t.Fatal("multiple changes still require an explicit Pod")
	}
}

func TestExplicitCandidateAndEmptyString(t *testing.T) {
	data := sample(t)
	extra := strings.Replace(strings.Split(data, "---")[1], "payments-v2-7d9c6f84b5-k8m2p", "another", 1)
	data = strings.Replace(data+"\n---\n"+extra, "release: payments-v2", `release: ""`, 1)
	if _, err := Reproduce(strings.NewReader(data), Options{}); err == nil {
		t.Fatal("ambiguous Pods")
	}
	x, err := Reproduce(strings.NewReader(data), Options{Service: "checkout-prod/payments-api", Pod: "checkout-prod/payments-v2-7d9c6f84b5-k8m2p"})
	if err != nil || x.RepresentedPods() != 1 || !strings.Contains(x.Decode(x.Explanation()), `release="",`) {
		t.Fatal(err)
	}
}

func TestVerifiedRejectsAlteredExample(t *testing.T) {
	svc := resource{"demo", "ns", map[string]string{"k": "first"}}
	pod := resource{"example", "ns", map[string]string{"k": "second"}}
	data, err := render(svc, pod)
	if err != nil || !verified(data, svc, pod, "k") {
		t.Fatal("valid example rejected")
	}
	for _, replacement := range []string{"first", "other"} {
		if verified(strings.ReplaceAll(data, "second", replacement), svc, pod, "k") {
			t.Fatal("incorrect snapshot accepted")
		}
	}
}

func FuzzReproduce(f *testing.F) {
	f.Add("v1", "a", "b")
	f.Add("v2", "worker", "worker")
	f.Fuzz(func(t *testing.T, version, expected, actual string) {
		if len(version)+len(expected)+len(actual) > 256 {
			return
		}
		src := fmt.Sprintf("apiVersion: %q\nkind: Service\nmetadata: {name: demo, namespace: lab}\nspec: {selector: {k: %q}}\n---\napiVersion: v1\nkind: Pod\nmetadata: {name: trial, namespace: lab, labels: {k: %q}}", version, expected, actual)
		x, err := Reproduce(strings.NewReader(src), Options{})
		if err != nil {
			return
		}
		if rows, err := x.Compact(); err != nil || !json.Valid([]byte(rows)) {
			t.Fatal("invalid selector comparison", err)
		}
		if x.Mismatch == x.Control || x.Control == "" {
			t.Fatal("invalid pair")
		}
	})
}
