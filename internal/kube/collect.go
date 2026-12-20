package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Collection records availability independently of the object counts.
type Collection struct {
	Input             io.Reader
	Templates, Slices string
	Events            *EventSummary
	Nodes             []string `json:"-"`
}

// CollectOptions enables additional read-only evidence groups.
type CollectOptions struct{ Workloads, Endpoints, Events, Diagnose, Nodes bool }

const (
	maxProjectedObjects = 1024
	maxProjectedBytes   = 4 << 20
)

var label = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")

// Collect uses the caller's trusted kubectl and credentials only after
// explicit selection. Required reads fail closed. Optional groups are
// all-or-nothing, including when a later read in a group fails.
func Collect(ctx context.Context, cluster, service string, options CollectOptions) (Collection, error) {
	ns, name, ok := strings.Cut(service, "/")
	if !ok || len(ns) > 63 || len(name) > 63 || !label.MatchString(ns) || !label.MatchString(name) || strings.TrimSpace(cluster) == "" {
		return Collection{}, errors.New("live inspection requires --context and --service namespace/name")
	}
	path, err := exec.LookPath("kubectl")
	if err != nil || !filepath.IsAbs(path) {
		return Collection{}, errors.New("install a trusted kubectl on PATH")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	read := func(resource string, flags ...string) ([]byte, error) {
		args := []string{"--context=" + cluster, "--namespace=" + ns, "--request-timeout=20s", "get", resource, "--output=json", "--chunk-size=250"}
		cmd := exec.CommandContext(ctx, path, append(args, flags...)...)
		cmd.WaitDelay = 2 * time.Second
		var out limited
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return nil, errors.New("kubectl read failed or exceeded response limit")
		}
		return out.data.Bytes(), nil
	}
	get := func(resource string, flags ...string) ([]Object, error) {
		data, err := read(resource, flags...)
		if err != nil {
			return nil, err
		}
		var list struct {
			Kind     string   `json:"kind"`
			Items    []Object `json:"items"`
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
		}
		if resource == "service" {
			var o Object
			if json.Unmarshal(data, &o) != nil || o.Kind != "Service" || o.Metadata.Name != name {
				return nil, errors.New("invalid Service response")
			}
			list.Items = []Object{o}
		} else if json.Unmarshal(data, &list) != nil || list.Kind != "List" || list.Items == nil || list.Metadata.Continue != "" {
			return nil, errors.New("invalid or incomplete kubectl List")
		}
		for i, o := range list.Items {
			if o.Metadata.Namespace != ns || strings.ToLower(o.Kind)+"s" != strings.Split(resource, ".")[0] && resource != "service" {
				return nil, errors.New("unexpected object from kubectl")
			}
			if o.Kind != "Service" {
				list.Items[i].Spec.Selector = nil
			}
		}
		return list.Items, nil
	}
	svc, err := get("service", name)
	if err != nil {
		return Collection{}, errors.New("cannot read the named Service with kubectl")
	}
	pods, err := get("pods")
	if err != nil {
		return Collection{}, errors.New("cannot read complete namespace Pod list with kubectl")
	}
	objects := append(svc, pods...)
	result := Collection{Templates: "not_requested", Slices: "not_requested"}
	if options.Workloads {
		result.Templates = "observed"
		start := len(objects)
		for _, kind := range []string{"deployments.apps", "statefulsets.apps", "daemonsets.apps", "replicasets.apps"} {
			items, err := get(kind)
			if err != nil {
				objects = objects[:start]
				result.Templates = "unavailable"
				break
			}
			objects = append(objects, items...)
		}
	}
	if options.Endpoints {
		items, err := get("endpointslices.discovery.k8s.io", "--selector=kubernetes.io/service-name="+name)
		if err != nil {
			result.Slices = "unavailable"
		} else {
			result.Slices = "no_slices"
			objects = append(objects, items...)
		}
	}
	if options.Events {
		data, err := read("events", "--field-selector=type=Warning")
		if err != nil {
			result.Events = &EventSummary{Status: "unavailable"}
		} else {
			result.Events = summarizeEvents(data, svc[0], objects)
		}
	}
	if ctx.Err() != nil {
		return Collection{}, ctx.Err()
	}
	// Node names are private join keys and never enter the projected List.
	svcSpec := svc[0].Spec
	for i := range objects {
		o := &objects[i]
		matchingPod := o.Kind == "Pod" && svcSpec.Type != "ExternalName" && len(svcSpec.Selector) > 0 && selected(svcSpec.Selector, o.Metadata.Labels)
		if options.Nodes && matchingPod && o.Spec.NodeName != "" {
			result.Nodes = append(result.Nodes, o.Spec.NodeName)
		}
		o.Spec.NodeName = ""
		if !options.Diagnose || (!matchingPod && o.Kind != "Deployment") {
			o.Metadata.Generation = 0
			o.Status.Observed = 0
			o.Status.Regular = nil
			o.Status.Init = nil
			for j := range o.Status.Conditions {
				o.Status.Conditions[j].Reason = ""
			}
		}
	}
	slices.Sort(result.Nodes)
	result.Nodes = slices.Compact(result.Nodes)
	result.Input, err = projectCollected(objects, result.Templates == "observed")
	return result, err
}

func projectCollected(objects []Object, workloadsIncluded bool) (io.Reader, error) {
	objects = dropEmptyReplicaSets(objects)
	if len(objects) > maxProjectedObjects {
		suggest := workloadsIncluded && fitsWithoutWorkloads(objects)
		return nil, liveLimitError(fmt.Sprintf("%d objects", maxProjectedObjects), 0, objects, suggest)
	}
	input, err := Project(objects)
	if err != nil {
		return nil, err
	}
	if p := input.(*Projection); len(p.data) > maxProjectedBytes {
		suggest := workloadsIncluded && fitsWithoutWorkloads(objects)
		return nil, liveLimitError(fmt.Sprintf("%d MiB", maxProjectedBytes>>20), len(p.data), objects, suggest)
	}
	return input, nil
}

func dropEmptyReplicaSets(objects []Object) []Object {
	referenced := map[string]bool{}
	for _, o := range objects {
		if o.Kind != "Pod" {
			continue
		}
		for _, ref := range o.Metadata.Owners {
			if ref.Controller && ref.UID != "" {
				referenced[ref.UID] = true
			}
		}
	}
	kept := make([]Object, 0, len(objects))
	for _, o := range objects {
		if o.Kind == "ReplicaSet" &&
			o.Spec.Replicas != nil && *o.Spec.Replicas == 0 &&
			o.Status.Replicas != nil && *o.Status.Replicas == 0 &&
			!referenced[o.Metadata.UID] {
			continue
		}
		kept = append(kept, o)
	}
	return kept
}

func fitsWithoutWorkloads(objects []Object) bool {
	kept := make([]Object, 0, min(len(objects), maxProjectedObjects))
	for _, o := range objects {
		switch o.Kind {
		case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet":
			continue
		}
		if len(kept) == maxProjectedObjects {
			return false
		}
		kept = append(kept, o)
	}
	base, err := Project(kept)
	return err == nil && len(base.(*Projection).data) <= maxProjectedBytes
}

func liveLimitError(limit string, size int, objects []Object, retryWithoutWorkloads bool) error {
	counts := map[string]int{}
	for _, o := range objects {
		counts[o.Kind]++
	}
	kinds := make([]string, 0, len(counts))
	for kind := range counts {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%s=%d", kind, counts[kind]))
	}
	detail := fmt.Sprintf("%d retained: %s", len(objects), strings.Join(parts, ", "))
	if size > 0 {
		detail = fmt.Sprintf("%d bytes, %s", size, detail)
	}
	msg := fmt.Sprintf("live inspection exceeds %s (%s)", limit, detail)
	if retryWithoutWorkloads {
		msg += ". Retry without --workloads"
	}
	return errors.New(msg)
}

// Limit data before JSON decoding, including unrelated Pod fields.
type limited struct{ data bytes.Buffer }

func (w *limited) Write(p []byte) (int, error) {
	if w.data.Len()+len(p) > 32<<20 {
		return 0, errors.New("kubectl output exceeds 32 MiB")
	}
	return w.data.Write(p)
}
