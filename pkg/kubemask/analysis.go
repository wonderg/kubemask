package kubemask

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Report is an identifier-free summary for one Service. Optional counts
// should only be interpreted together with their evidence status.
type Report struct {
	Diagnosis      *Diagnosis  `json:"diagnosis,omitempty"`
	SchemaVersion  string      `json:"schemaVersion"`
	Scope          string      `json:"scope"`
	Selection      Selection   `json:"selection"`
	Candidates     Candidates  `json:"candidates"`
	Reproduction   string      `json:"reproduction"`
	Templates      Templates   `json:"templates"`
	EndpointSlices Slices      `json:"endpointSlices"`
	NamedPorts     []NamedPort `json:"namedPorts"`
}

// Selection counts examined Pods, selector matches and their readiness states.
type Selection struct {
	Status       string `json:"status"`
	PodsExamined int    `json:"podsExamined"`
	Matched      int    `json:"matched"`
	Ready        int    `json:"activeReady"`
	Unready      int    `json:"activeUnready"`
	Unknown      int    `json:"unknownReadiness"`
	Inactive     int    `json:"inactive"`
}

// Candidates summarizes how close the supplied Pods are to matching a selector.
type Candidates struct {
	OneValue      int     `json:"oneValue"`
	OneMissingKey int     `json:"oneMissingKey"`
	Multiple      int     `json:"multipleDifferences"`
	Nearest       int     `json:"nearestDistance,omitempty"`
	Ties          int     `json:"nearestPods"`
	NearestGroups int     `json:"nearestGroups"`
	Groups        []Group `json:"groups"`
}

// Group counts Pods with the same missing selector keys and differing label values.
type Group struct {
	Missing     int `json:"missingKeys"`
	Different   int `json:"differentValues"`
	Pods        int `json:"pods"`
	Controllers int `json:"knownControllers"`
	Unresolved  int `json:"podsWithoutResolvedController"`
}

type difference struct {
	service, pod resource
	keys         []string
	missing      int
	pods         int // Number of eligible Pods this comparison represents.
}

// Use the same comparison for inspection, selection and round-trip checks.
// Missing keys are distinct from keys present with the valid empty value.
func compare(svc, pod resource) difference {
	d := difference{service: svc, pod: pod, pods: 1}
	for k, v := range svc.fields {
		if got, ok := pod.fields[k]; !ok || got != v {
			if !ok {
				d.missing++
			}
			d.keys = append(d.keys, k)
		}
	}
	slices.Sort(d.keys)
	return d
}

// For one Service, only the sorted differences distinguish label patterns.
// Label syntax excludes '=' and NUL. A missing label differs from an empty one.
func (d difference) pattern() string {
	var b strings.Builder
	for _, k := range d.keys {
		v, ok := d.pod.fields[k]
		b.WriteString(k + "=" + strconv.FormatBool(ok) + "=" + v + "\x00")
	}
	return b.String()
}

type analysis struct {
	svc          resource
	matching     []resource
	alternatives []difference
	examined     int
}

func (s *snapshot) analyze(service string) (analysis, error) {
	svc, ok := s.services[service]
	if service == "" && len(s.services) == 1 {
		for _, svc = range s.services {
			ok = true
		}
	}
	if !ok {
		return analysis{}, errors.New("select one Service with --service namespace/name")
	}
	a := analysis{svc: svc}
	for _, pod := range s.pods {
		if pod.ns != svc.ns {
			continue
		}
		a.examined++
		if len(svc.fields) == 0 {
			continue
		}
		if matches(svc.fields, pod.fields) {
			a.matching = append(a.matching, pod)
		} else {
			a.alternatives = append(a.alternatives, compare(svc, pod))
		}
	}
	return a, nil
}

// Changes opts into additional counterfactuals. A zero value keeps the
// original one-value contract. Multi-key changes require an explicit Pod.
type Changes struct {
	IncludeMissing bool
	MaxChanges     int
}

func (a analysis) choose(pod string, policy Changes) (difference, error) {
	if len(a.svc.fields) == 0 {
		return difference{}, errSelector
	}
	if len(a.matching) > 0 {
		return difference{}, errors.New("the Service already matches a supplied Pod in its namespace")
	}
	if policy.MaxChanges == 0 {
		policy.MaxChanges = 1
	}
	if policy.MaxChanges < 1 || policy.MaxChanges > 8 || (policy.MaxChanges > 1 && pod == "") {
		return difference{}, errors.New("use 1 to 8 changes and select --pod for multiple changes")
	}
	var result difference
	for _, d := range a.alternatives {
		if pod != "" && d.pod.id() != pod || len(d.keys) > policy.MaxChanges || d.missing > 0 && !policy.IncludeMissing {
			continue
		}
		if result.pods == 0 {
			result = d
			continue
		}
		if d.pattern() != result.pattern() {
			return difference{}, errors.New("multiple candidate Pods: select one with --pod namespace/name")
		}
		result.pods++
		// The alias must decode to the same Pod regardless of map iteration order.
		if d.pod.name < result.pod.name {
			result.pod = d.pod
		}
	}
	if result.pods == 0 {
		return difference{}, errors.New("no eligible Pod in the Service namespace under the selected change limits")
	}
	return result, nil
}

// Inspect returns aggregate evidence about supplied objects. Identifiers,
// labels and any raw input stay out of the report.
func Inspect(input io.Reader, service string) (Report, error) {
	return InspectWith(input, Options{Service: service})
}

// InspectWith returns aggregate evidence using options such as a default Namespace.
func InspectWith(input io.Reader, opts Options) (Report, error) {
	return inspect(input, opts, false)
}

// Diagnose adds container and rollout evidence to an offline inspection.
func Diagnose(input io.Reader, service string) (Report, error) {
	return DiagnoseWith(input, Options{Service: service})
}

// DiagnoseWith adds container and rollout evidence using options such as a default Namespace.
func DiagnoseWith(input io.Reader, opts Options) (Report, error) {
	return inspect(input, opts, true)
}

func inspect(input io.Reader, opts Options, diagnose bool) (Report, error) {
	s, err := parse(input, true, opts.Namespace)
	if err != nil {
		return Report{}, err
	}
	a, err := s.analyze(opts.Service)
	if err != nil {
		return Report{}, err
	}
	r := Report{
		SchemaVersion: "v1alpha1", Scope: "supplied_objects",
		Selection:    Selection{PodsExamined: a.examined, Matched: len(a.matching)},
		Reproduction: "not_applicable", NamedPorts: []NamedPort{},
	}
	r.Candidates.Groups = []Group{}
	switch {
	case s.objects["Service/"+a.svc.id()].Spec.Type == "ExternalName":
		r.Selection.Status = "external_name"
	case len(a.svc.fields) == 0:
		r.Selection.Status = "selectorless"
	case len(a.matching) > 0:
		r.Selection.Status = "matched"
	default:
		r.Selection.Status = "zero_matches"
		r.Candidates = s.group(a)
		r.Reproduction = r.Candidates.defaultReproduction()
	}
	s.evidence(&r, a)
	if diagnose {
		r.Diagnosis = s.diagnose(a)
	}
	return r, nil
}

func (c Candidates) defaultReproduction() string {
	if c.OneValue == 0 {
		return "no_candidate"
	}
	// Missing keys can tie at distance one but are ineligible by default.
	for _, g := range c.Groups {
		if g.Different == 1 && g.Missing == 0 && g.Pods == c.OneValue {
			return "available"
		}
	}
	return "ambiguous"
}

func (s *snapshot) group(a analysis) Candidates {
	c := Candidates{Groups: []Group{}}
	groups := map[string]*Group{}
	owners := map[string]map[string]bool{}
	controllers := map[string]bool{}
	parents := map[string]string{}
	for _, o := range s.objects {
		if o.Metadata.Namespace != a.svc.ns || o.Metadata.UID == "" {
			continue
		}
		switch o.Kind {
		case "ReplicaSet":
			parents[o.Metadata.UID] = controller(o)
			fallthrough
		case "Deployment", "StatefulSet", "DaemonSet":
			controllers[o.Metadata.UID] = true
		}
	}
	for _, d := range a.alternatives {
		n := len(d.keys)
		switch {
		case n > 1:
			c.Multiple++
		case d.missing == 1:
			c.OneMissingKey++
		default:
			c.OneValue++
		}
		if c.Nearest == 0 || n < c.Nearest {
			c.Nearest = n
			c.Ties = 0
		}
		if n == c.Nearest {
			c.Ties++
		}
		id := d.pattern()
		if groups[id] == nil {
			groups[id] = &Group{Missing: d.missing, Different: n - d.missing}
			owners[id] = map[string]bool{}
		}
		groups[id].Pods++
		uid := controller(s.objects["Pod/"+d.pod.id()])
		if parent := parents[uid]; parent != "" {
			uid = parent
		}
		if uid != "" {
			owners[id][uid] = true
		}
		if !controllers[uid] {
			groups[id].Unresolved++
		}
	}
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		g := groups[id]
		g.Controllers = len(owners[id])
		if g.Missing+g.Different == c.Nearest {
			c.NearestGroups++
		}
		c.Groups = append(c.Groups, *g)
	}
	slices.SortStableFunc(c.Groups, func(x, y Group) int { return (x.Missing + x.Different) - (y.Missing + y.Different) })
	return c
}
