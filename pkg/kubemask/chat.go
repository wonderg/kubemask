package kubemask

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
)

// Each row is [key, selector value, current Pod value]. A nil third entry
// denotes absence. The control Pod has exactly the selector's key/value pairs.
type comparison struct {
	Namespace string       `json:"namespace"`
	Service   string       `json:"service"`
	Pod       string       `json:"pod"`
	Labels    [][3]*string `json:"labels"`
}

func compareLabels(svc, pod resource) comparison {
	c := comparison{Namespace: svc.ns, Service: svc.name, Pod: pod.name}
	for _, key := range slices.Sorted(maps.Keys(svc.fields)) {
		want := svc.fields[key]
		row := [3]*string{&key, &want, nil}
		if got, ok := pod.fields[key]; ok {
			row[2] = &got
		}
		c.Labels = append(c.Labels, row)
	}
	return c
}

// Compact returns only verified selector evidence. Reconstruct both label
// maps from the serialized rows and compare with the original YAML pair.
func (e Example) Compact() (string, error) {
	invalid := errors.New("could not verify compact comparison")
	var c comparison
	data, err := json.Marshal(e.compact)
	if err != nil || json.Unmarshal(data, &c) != nil || len(c.Labels) == 0 {
		return "", invalid
	}
	svc := resource{c.Service, c.Namespace, map[string]string{}}
	pod := resource{c.Pod, c.Namespace, map[string]string{}}
	for _, row := range c.Labels {
		if row[0] == nil || row[1] == nil {
			return "", invalid
		}
		k := *row[0]
		if _, ok := svc.fields[k]; ok {
			return "", invalid
		}
		svc.fields[k] = *row[1]
		if row[2] != nil {
			pod.fields[k] = *row[2]
		}
	}
	delta := compare(svc, pod)
	if len(delta.keys) == 0 || !verified(e.Mismatch, svc, pod, delta.keys...) {
		return "", invalid
	}
	pod.fields = svc.fields
	if !verified(e.Control, svc, pod) {
		return "", invalid
	}
	return string(data), nil
}

const sessionVersion = "KMC1"

// NewChat issues an opaque private session. Only a random key and a keyed
// digest of the input and selection are saved, never the alias map.
func NewChat(r io.Reader, opts Options, policy Changes) (Example, []byte, error) {
	key := make([]byte, 32)
	rand.Read(key)
	return session(r, opts, policy, key, nil)
}

// ResumeChat rebuilds the same aliases from the exact original input.
func ResumeChat(r io.Reader, opts Options, policy Changes, data []byte) (Example, error) {
	if len(data) != len(sessionVersion)+32+sha256.Size || string(data[:len(sessionVersion)]) != sessionVersion {
		return Example{}, errors.New("invalid local chat session")
	}
	x, _, err := session(r, opts, policy, data[len(sessionVersion):len(sessionVersion)+32], data[len(sessionVersion)+32:])
	return x, err
}

func session(r io.Reader, opts Options, policy Changes, key, expected []byte) (Example, []byte, error) {
	mac := hmac.New(sha256.New, key)
	// Quote each string so newlines and separators cannot move a field
	// boundary. A hash.Hash accepts all writes without error.
	_, _ = fmt.Fprintf(mac, "%q\n%q\n%d\n%t\n", opts.Service, opts.Pod, policy.MaxChanges, policy.IncludeMissing)
	if opts.Namespace != "" {
		_, _ = fmt.Fprintf(mac, "%q\n", opts.Namespace)
	}
	pair, err := choosePair(io.TeeReader(r, mac), opts, policy)
	tag := mac.Sum(nil)
	if expected != nil && !hmac.Equal(tag, expected) {
		return Example{}, nil, errors.New("chat session does not match the input and selection options")
	}
	var x Example
	if err == nil {
		x, err = generate(pair, hex.EncodeToString(tag[:6]))
	}
	if err != nil {
		return Example{}, nil, err
	}
	return x, append(append([]byte(sessionVersion), key...), tag...), nil
}
