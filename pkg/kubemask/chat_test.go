package kubemask

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompactComparison(t *testing.T) {
	input := sample(t)
	for _, tc := range []struct {
		data    string
		opts    Options
		policy  Changes
		missing bool
	}{
		{input, Options{}, Changes{}, false},
		{strings.Replace(input, "release: payments-v2", "layer: payments-v2", 1), Options{}, Changes{IncludeMissing: true}, true},
		{strings.Replace(input, "app: payments", "app: payments-v1", 1), Options{Pod: "checkout-prod/payments-v2-7d9c6f84b5-k8m2p"}, Changes{MaxChanges: 2}, false},
	} {
		x, err := ReproduceWith(strings.NewReader(tc.data), tc.opts, tc.policy)
		if err != nil {
			t.Fatal(err)
		}
		b, err := x.Compact()
		if err != nil || !json.Valid([]byte(b)) || strings.Contains(b, "payments") || strings.Contains(b, "null") != tc.missing {
			t.Fatal(err, b)
		}
		var c struct{ Labels [][]*string }
		if err := json.Unmarshal([]byte(b), &c); err != nil || len(c.Labels) != 2 {
			t.Fatal(err, b)
		}
		var differences int
		for _, row := range c.Labels {
			if len(row) != 3 || row[0] == nil || row[1] == nil {
				t.Fatal(b)
			}
			if row[2] == nil || *row[2] != *row[1] {
				differences++
			}
		}
		if differences != max(tc.policy.MaxChanges, 1) {
			t.Fatal(b)
		}
		if tc.policy.MaxChanges == 2 && *c.Labels[0][1] != *c.Labels[1][1] {
			t.Fatal("lost equality")
		}
	}
	if _, err := (Example{}).Compact(); err == nil {
		t.Fatal("accepted unverified example")
	}
}

func TestSessionBinding(t *testing.T) {
	data := sample(t)
	x, key, err := NewChat(strings.NewReader(data), Options{}, Changes{})
	if err != nil {
		t.Fatal(err)
	}
	y, err := ResumeChat(strings.NewReader(data), Options{}, Changes{}, key)
	if err != nil || x.Mismatch != y.Mismatch || x.Control != y.Control {
		t.Fatal(err)
	}
	if _, err := ResumeChat(strings.NewReader(data+"\n"), Options{}, Changes{}, key); err == nil {
		t.Fatal("changed input")
	}
	key[len(key)-1] ^= 1
	if _, err := ResumeChat(strings.NewReader(data), Options{}, Changes{}, key); err == nil {
		t.Fatal("corrupt session")
	}
}

func TestRejectAlteredComparison(t *testing.T) {
	x, err := Reproduce(strings.NewReader(sample(t)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	original, err := x.Compact()
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*comparison){
		func(c *comparison) { c.Labels[0][0] = nil },
		func(c *comparison) { c.Labels[0][1] = nil },
		func(c *comparison) { c.Labels[1][0] = c.Labels[0][0] },
		func(c *comparison) { c.Labels[1][2] = c.Labels[1][1] },
		func(c *comparison) { c.Labels[0][2] = nil },
		func(c *comparison) { c.Service = "other" },
		func(c *comparison) { c.Labels = c.Labels[1:] },
	} {
		var c comparison
		if err := json.Unmarshal([]byte(original), &c); err != nil {
			t.Fatal(err)
		}
		change(&c)
		y := x
		y.compact = c
		if out, err := y.Compact(); err == nil || out != "" {
			t.Fatal("altered comparison accepted")
		}
	}
	x.Control = x.Mismatch
	if out, err := x.Compact(); err == nil || out != "" {
		t.Fatal("altered control accepted")
	}
}

func TestPrivateSessionValidation(t *testing.T) {
	data := sample(t)
	x, key, err := NewChat(strings.NewReader(data), Options{}, Changes{})
	if err != nil {
		t.Fatal(err)
	}
	y, other, err := NewChat(strings.NewReader(data), Options{}, Changes{})
	if err != nil || x.Mismatch == y.Mismatch || string(key) == string(other) {
		t.Fatal("reused session")
	}
	for _, bad := range [][]byte{nil, key[:len(key)-1], append([]byte("BAD!"), key[4:]...), append(append([]byte{}, key...), 0), append(append([]byte{}, other[:36]...), key[36:]...)} {
		if z, err := ResumeChat(strings.NewReader(data), Options{}, Changes{}, bad); err == nil || z.Mismatch != "" {
			t.Fatal("invalid session accepted")
		}
	}
	for _, opt := range []Options{{Service: "checkout-prod/payments-api"}, {Pod: "checkout-prod/payments-v2-7d9c6f84b5-k8m2p"}} {
		if _, err := ResumeChat(strings.NewReader(data), opt, Changes{}, key); err == nil {
			t.Fatal("accepted changed selection")
		}
	}
	if bad, b, err := NewChat(strings.NewReader("invalid"), Options{}, Changes{}); err == nil || b != nil || bad.Mismatch != "" {
		t.Fatal("issued session for invalid source")
	}
}

func TestChatSessionNamespaceBinding(t *testing.T) {
	noNS := `apiVersion: v1
kind: Service
metadata: {name: shop}
spec: {selector: {app: cart, tier: api}}
---
apiVersion: v1
kind: Pod
metadata: {name: cart-1, labels: {app: cart, tier: worker}}
`
	x, key, err := NewChat(strings.NewReader(noNS), Options{Namespace: "lab"}, Changes{})
	if err != nil {
		t.Fatal(err)
	}
	y, err := ResumeChat(strings.NewReader(noNS), Options{Namespace: "lab"}, Changes{}, key)
	if err != nil || x.Mismatch != y.Mismatch || x.Control != y.Control {
		t.Fatalf("expected matching resume, got err=%v", err)
	}
	for _, opt := range []Options{{}, {Namespace: "other"}} {
		if _, err := ResumeChat(strings.NewReader(noNS), opt, Changes{}, key); err == nil {
			t.Fatalf("accepted mismatched namespace option %+v", opt)
		}
	}

	data := sample(t)
	_, plainKey, err := NewChat(strings.NewReader(data), Options{}, Changes{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ResumeChat(strings.NewReader(data), Options{Namespace: "checkout-prod"}, Changes{}, plainKey); err == nil {
		t.Fatal("accepted session created without --namespace when resumed with --namespace")
	}
}
