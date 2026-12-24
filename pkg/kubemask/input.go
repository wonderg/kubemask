// Package kubemask helps you troubleshoot Kubernetes locally and prepare
// fictional examples for AI assistants without sharing production YAML.
//
// [Inspect] summarizes Service selection and endpoints. [Diagnose] adds
// container and rollout health. [Reproduce] builds two fictional examples
// for a Service selector mismatch. Only explicitly generated fields enter
// an example. [Example.Decode] restores original names and values locally.
package kubemask

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	yamltoken "github.com/goccy/go-yaml/token"

	"github.com/wonderg/kubemask/internal/kube"
)

const maxInput = 4 << 20
const maxObjects = 1024
const maxLabels = 128

var (
	errInput      = errors.New("invalid or ambiguous YAML: use rendered manifests with plain string fields, unique keys and no aliases")
	errIdentity   = errors.New("inspected resources need a valid name and explicit namespace")
	errLabels     = errors.New("invalid Kubernetes labels or selector: quote boolean and numeric strings")
	errSelector   = errors.New("expected a Service with a nonempty selector, excluding ExternalName")
	errNamespace  = errors.New("invalid --namespace: use a DNS label")
	errNSConflict = errors.New("resource namespace conflicts with --namespace")
)

type resource struct {
	name, ns string
	fields   map[string]string
}

func (r resource) id() string { return r.ns + "/" + r.name }

type snapshot struct {
	services, pods map[string]resource
	objects        map[string]kube.Object // optional, inspection only
	count          int
	defaultNS      string
}

// Only accept a tree of plain YAML values. Reject explicit tags and
// references before looking up any fields, including in unused resources.
func checkNode(n ast.Node, depth int) error {
	if depth > 64 {
		return errors.New("input exceeds 64 levels of nesting. Remove unrelated nested fields")
	}
	switch node := n.(type) {
	case *ast.AnchorNode, *ast.AliasNode, *ast.TagNode, *ast.DirectiveNode, *ast.MergeKeyNode:
		return errInput
	case *ast.MappingNode:
		seen := make(map[string]bool, len(node.Values))
		for _, item := range node.Values {
			key, ok := item.Key.(*ast.StringNode)
			if !ok || seen[key.Value] {
				return errInput
			}
			seen[key.Value] = true
			if err := checkNode(item.Value, depth+1); err != nil {
				return err
			}
		}
	case *ast.SequenceNode:
		for _, child := range node.Values {
			if err := checkNode(child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func field(n ast.Node, key string) ast.Node {
	if m, ok := n.(*ast.MappingNode); ok {
		for _, item := range m.Values {
			if k, ok := item.Key.(*ast.StringNode); ok && k.Value == key {
				return item.Value
			}
		}
	}
	return nil
}

func stringValue(n ast.Node) (string, bool) {
	s, ok := n.(*ast.StringNode)
	if !ok {
		return "", false
	}
	if s.Token.Type == yamltoken.StringType {
		// Avoid YAML 1.1 boolean coercion in other readers.
		switch strings.ToLower(s.Value) {
		case "y", "n", "yes", "no", "on", "off":
			return "", false
		}
	}
	return s.Value, true
}

func validLabel(key, value string) bool {
	return validLabelKey(key) && (value == "" || validLabelPart(value))
}

func validProtocol(proto string) bool {
	return proto == "" || proto == "TCP" || proto == "UDP" || proto == "SCTP"
}

func validServiceType(typ string) bool {
	return typ == "ClusterIP" || typ == "LoadBalancer" || typ == "NodePort" || typ == "ExternalName"
}

func readLabels(n ast.Node) (map[string]string, error) {
	values := map[string]string{}
	if n == nil {
		return values, nil
	}
	m, ok := n.(*ast.MappingNode)
	if !ok {
		return nil, errLabels
	}
	if len(m.Values) > maxLabels {
		return nil, errors.New("label or selector map exceeds 128 entries. Keep all selector keys and omit unrelated labels")
	}
	for _, item := range m.Values {
		key, kok := stringValue(item.Key)
		value, vok := stringValue(item.Value)
		if !kok || !vok || !validLabel(key, value) {
			return nil, errLabels
		}
		values[key] = value
	}
	return values, nil
}

var versions = map[string]string{
	"Pod": "v1", "Service": "v1", "Deployment": "apps/v1", "StatefulSet": "apps/v1",
	"DaemonSet": "apps/v1", "ReplicaSet": "apps/v1", "EndpointSlice": "discovery.k8s.io/v1",
}

// A typed list can omit kind and apiVersion on its children. Mixed Lists
// cannot. Never drop a trailing item or a continuation token silently.
func (s *snapshot) add(n ast.Node, parent, inherited string) error {
	kind, ok := stringValue(field(n, "kind"))
	version, vok := stringValue(field(n, "apiVersion"))
	if parent != "" && parent != "List" {
		want := strings.TrimSuffix(parent, "List")
		if field(n, "kind") == nil {
			kind, ok = want, true
		}
		if field(n, "apiVersion") == nil {
			version, vok = inherited, true
		}
		if kind != want || version != inherited {
			return errInput
		}
	}
	if !ok || !vok || kind == "" || version == "" {
		return errInput
	}
	if strings.HasSuffix(kind, "List") {
		typ := strings.TrimSuffix(kind, "List")
		if parent != "" || (kind == "List" && version != "v1") || (kind != "List" && versions[typ] != version) {
			return errInput
		}
		items, ok := field(n, "items").(*ast.SequenceNode)
		if !ok {
			return errInput
		}
		if token := field(field(n, "metadata"), "continue"); token != nil {
			if v, ok := stringValue(token); !ok || v != "" {
				return errors.New("incomplete List: supply every page")
			}
		}
		for i, item := range items.Values {
			if err := s.add(item, kind, version); err != nil {
				return fmt.Errorf("item %d: %w", i+1, err)
			}
		}
		return nil
	}
	s.count++
	if s.count > maxObjects {
		return errors.New("input exceeds 1024 objects after List expansion. Keep one Service and all Pods in its namespace")
	}
	primary := kind == "Service" || kind == "Pod"
	if !primary && (s.objects == nil || versions[kind] == "") {
		return nil
	}
	if versions[kind] != version {
		return errInput
	}
	meta := field(n, "metadata")
	name, _ := stringValue(field(meta, "name"))
	nsNode := field(meta, "namespace")
	ns, nsOK := stringValue(nsNode)
	if nsNode != nil && !nsOK {
		return errIdentity
	}
	if ns == "" {
		ns = s.defaultNS
	}
	if s.defaultNS != "" && ns != s.defaultNS {
		return errNSConflict
	}
	if !validDNSLabel(ns) || !validSubdomain(name) {
		return errIdentity
	}
	if s.objects != nil {
		var obj kube.Object
		if err := yaml.NodeToValue(n, &obj); err != nil {
			return errInput
		}
		obj.Metadata.Namespace = ns
		// Only allow validated enum values to enter the public report.
		if kind == "Service" {
			for _, p := range obj.Spec.Ports {
				if !validProtocol(p.Protocol) {
					return errors.New("unsupported Service port protocol")
				}
			}
		}
		obj.Kind = kind
		id := kind + "/" + ns + "/" + name
		if _, ok := s.objects[id]; ok {
			return errors.New("duplicate resource identity in input")
		}
		if kind == "Deployment" || kind == "DaemonSet" || kind == "StatefulSet" {
			meta := field(field(field(n, "spec"), "template"), "metadata")
			labels, err := readLabels(field(meta, "labels"))
			if err != nil {
				return err
			}
			obj.Spec.Template.Metadata.Labels = labels
		}
		s.objects[id] = obj
	}
	if !primary {
		return nil
	}
	r := resource{name: name, ns: ns}
	target := s.pods
	values := field(meta, "labels")
	if kind == "Service" {
		if !validDNSLabel(name) {
			return errIdentity
		}
		target = s.services
		spec := field(n, "spec")
		values = field(spec, "selector")
		if node := field(spec, "type"); node != nil {
			typ, _ := stringValue(node)
			if !validServiceType(typ) {
				return errInput
			}
			if typ == "ExternalName" {
				values = nil
			}
		}
	}
	var err error
	if r.fields, err = readLabels(values); err != nil {
		return err
	}
	if _, exists := target[r.id()]; exists {
		return errors.New("duplicate resource identity in input")
	}
	target[r.id()] = r
	return nil
}

func readSnapshot(input io.Reader) (*snapshot, error) { return parse(input, false, "") }
func parse(input io.Reader, inspect bool, defaultNS string) (*snapshot, error) {
	if defaultNS != "" && !validDNSLabel(defaultNS) {
		return nil, errNamespace
	}
	var data []byte
	var items []kube.Object
	if projection, ok := input.(*kube.Projection); inspect && ok {
		data, items = projection.Take()
	} else {
		var err error
		data, err = io.ReadAll(io.LimitReader(input, maxInput+1))
		if err != nil {
			return nil, errors.New("unable to read input")
		}
	}
	if len(data) > maxInput {
		return nil, errors.New("manifest exceeds 4 MiB. Omit unrelated fields and keep all Pods in the Service namespace")
	}
	if items != nil {
		if fast := projectedSnapshot(items); fast != nil {
			return fast, nil
		}
	}
	s := &snapshot{services: map[string]resource{}, pods: map[string]resource{}, defaultNS: defaultNS}
	if inspect {
		s.objects = map[string]kube.Object{}
	}
	if len(data) == 0 {
		return nil, errInput
	}
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return nil, errInput
	}
	if len(file.Docs) > maxObjects {
		return nil, errors.New("input exceeds 1024 documents. Keep one Service and all Pods in its namespace")
	}
	for i, doc := range file.Docs {
		if doc.Body == nil {
			continue
		}
		if err := checkNode(doc.Body, 0); err != nil {
			return nil, err
		}
		if err := s.add(doc.Body, "", ""); err != nil {
			return nil, fmt.Errorf("document %d: %w", i+1, err)
		}
	}
	return s, nil
}

// Options disambiguates a snapshot with multiple Services or Pod label patterns.
// Both names use namespace/name. For one eligible pattern, reproduction
// defaults to the first Pod by name. Multiple changes require an explicit Pod.
// Namespace fills missing or empty metadata.namespace values without
// overriding an explicit namespace that differs.
type Options struct {
	Service   string
	Pod       string
	Namespace string
}
