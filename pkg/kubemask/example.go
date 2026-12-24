package kubemask

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// Example holds the verified YAML pair. The reverse mapping lives only
// in the decoder closure and is never part of a serialized Example.
type Example struct {
	Mismatch string
	Control  string
	decode   func(string) string
	summary  string
	compact  comparison
	pods     int
}

// RepresentedPods counts eligible Pods that share the example's label pattern.
// An explicit Pod selection represents only that Pod. Keep this count local.
func (e Example) RepresentedPods() int { return e.pods }

// Decode restores only complete aliases issued for this example. Unknown
// tokens are untouched. Treat the returned text as private.
func (e Example) Decode(response string) string {
	if e.decode == nil {
		return response
	}
	return e.decode(response)
}

// Explanation returns the offline diagnosis with synthetic names.
func (e Example) Explanation() string { return e.summary }

var token = regexp.MustCompile(`[\p{L}\p{M}\p{N}_-]+`)

func decoder(names map[string]string) func(string) string {
	return func(text string) string {
		return token.ReplaceAllStringFunc(text, func(word string) string {
			if original, ok := names[word]; ok {
				if original == "" {
					return `""`
				}
				return original
			}
			return word
		})
	}
}

// Reproduce reads a bounded YAML stream. It returns an error rather than
// returning a partial example if any invariant fails.
func Reproduce(r io.Reader, opts Options) (Example, error) {
	return ReproduceWith(r, opts, Changes{})
}

// ReproduceWith permits explicit, bounded extensions to the default change.
func ReproduceWith(r io.Reader, opts Options, policy Changes) (Example, error) {
	original, err := choosePair(r, opts, policy)
	if err != nil {
		return Example{}, err
	}
	var id [6]byte
	rand.Read(id[:])
	return generate(original, hex.EncodeToString(id[:]))
}

func choosePair(r io.Reader, opts Options, policy Changes) (difference, error) {
	s, err := parse(r, false, opts.Namespace)
	if err != nil {
		return difference{}, err
	}
	a, err := s.analyze(opts.Service)
	if err != nil {
		return difference{}, err
	}
	return a.choose(opts.Pod, policy)
}

func generate(original difference, id string) (Example, error) {
	ns, svcName, podName := "ns-"+id, "service-"+id, "pod-"+id
	names := map[string]string{ns: original.service.ns, svcName: original.service.name, podName: original.pod.name}
	values := map[string]string{}
	alias := func(value string) string {
		if a, ok := values[value]; ok {
			return a
		}
		a := "value-" + id + "-" + strconv.Itoa(len(values)+1)
		names[a] = value
		values[value] = a
		return a
	}
	svc := resource{svcName, ns, map[string]string{}}
	pod := resource{podName, ns, map[string]string{}}
	var changed []string
	for i, key := range slices.Sorted(maps.Keys(original.service.fields)) {
		k := "key-" + id + "-" + strconv.Itoa(i+1)
		names[k] = key
		svc.fields[k] = alias(original.service.fields[key])
		if v, present := original.pod.fields[key]; present {
			pod.fields[k] = alias(v)
		}
		if slices.Contains(original.keys, key) {
			changed = append(changed, k)
		}
	}
	control := resource{podName, ns, maps.Clone(svc.fields)}
	failure, err := render(svc, pod)
	if err != nil {
		return Example{}, err
	}
	passing, err := render(svc, control)
	if err != nil {
		return Example{}, err
	}
	if !verified(failure, svc, pod, changed...) || !verified(passing, svc, control) {
		return Example{}, errors.New("could not verify generated examples")
	}
	explanation := fmt.Sprintf("Service %s in %s selects no supplied Pods. ", svc.name, ns)
	for _, k := range changed {
		if got, ok := pod.fields[k]; ok {
			explanation += fmt.Sprintf("Pod %s has %s=%s, but the selector requires %s=%s. ", pod.name, k, got, k, svc.fields[k])
		} else {
			explanation += fmt.Sprintf("Pod %s lacks %s, but the selector requires %s=%s. ", pod.name, k, k, svc.fields[k])
		}
	}
	if len(changed) == 1 && original.missing == 1 {
		explanation += "The control adds only the missing Pod label."
	} else if len(changed) == 1 {
		explanation += "The control changes only this Pod label."
	} else {
		explanation += fmt.Sprintf("The control sets %d Pod labels for comparison only.", len(changed))
	}
	return Example{
		Mismatch: failure, Control: passing, decode: decoder(names),
		summary: explanation, compact: compareLabels(svc, pod), pods: original.pods,
	}, nil
}

// Build from scratch. Never copy a manifest and try to find all the
// sensitive fields afterward.
func render(svc, pod resource) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b, yaml.Indent(2), yaml.IndentSequence(true))
	objects := []map[string]any{
		{"apiVersion": "v1", "kind": "Service", "metadata": map[string]string{"name": svc.name, "namespace": svc.ns},
			"spec": map[string]any{"selector": svc.fields, "ports": []map[string]int{{"port": 80}}}},
		{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": pod.name, "namespace": pod.ns, "labels": pod.fields},
			"spec": map[string]any{"containers": []map[string]string{{"name": "example", "image": "example.invalid/placeholder:v1"}}}},
	}
	for _, obj := range objects {
		if err := enc.Encode(obj); err != nil {
			return "", errors.New("cannot serialize example")
		}
	}
	if err := enc.Close(); err != nil {
		return "", errors.New("cannot finish example")
	}
	return b.String(), nil
}

// Re-read the exact export, including the control. Preserving zero
// matches alone would miss a different failure (such as a lost key).
func verified(data string, svc, pod resource, wantKeys ...string) bool {
	s, err := readSnapshot(strings.NewReader(data))
	if err != nil || len(s.services) != 1 || len(s.pods) != 1 {
		return false
	}
	a, b := s.services[svc.id()], s.pods[pod.id()]
	if a.ns != b.ns || !maps.Equal(a.fields, svc.fields) || !maps.Equal(b.fields, pod.fields) {
		return false
	}
	if matches(a.fields, b.fields) != (len(wantKeys) == 0) {
		return false
	}
	// Check the precise change set independent of map traversal order.
	keys := slices.Clone(wantKeys)
	slices.Sort(keys)
	return slices.Equal(compare(a, b).keys, keys)
}
