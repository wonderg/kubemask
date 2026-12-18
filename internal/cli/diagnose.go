package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wonderg/kubemask/internal/eks"
	"github.com/wonderg/kubemask/pkg/kubemask"
)

type finding struct {
	Evidence string `json:"evidence"`
	Count    int    `json:"count"`
	Next     string `json:"nextCheck"`
}

// Direct observations precede contextual warnings and previous terminations.
// In particular, infrastructure evidence is never used to assign a cause.
func (r *inspection) explain() {
	d := r.Diagnosis
	if d == nil {
		return
	}
	r.Privacy = "Local only. Counts and fixed categories omit names, identifiers, images, endpoints and messages."
	if r.Scope == "namespace_reads" {
		r.Privacy += " Read Service and Pods."
		if r.Templates.Status != "not_requested" {
			r.Privacy += " Requested workloads."
		}
		if r.EndpointSlices.Status != "not_requested" {
			r.Privacy += " Requested EndpointSlices."
		}
		if r.Events != nil {
			r.Privacy += " Requested namespace warnings."
		}
		if r.EKS != nil {
			r.Privacy += " Requested EKS health."
			if r.EKS.NodeGroups != nil {
				r.Privacy += " Checked assigned Node mappings."
			}
		}
	} else {
		r.Privacy += " Supplied objects only."
	}
	add := func(what string, n int, next string) { r.Findings = append(r.Findings, finding{what, n, next}) }
	if r.Templates.AllScaledToZero && r.Selection.Status == "zero_matches" {
		add("Matching templates scaled to zero", r.Templates.Matching, "Check intended replica counts.")
	} else if r.Scope == "supplied_objects" && r.Selection.Status == "zero_matches" && r.Selection.PodsExamined == 0 {
		add("Pods supplied from the Service namespace", 0, "Include all Pods in the Service namespace in the input before comparing labels.")
	} else if r.Selection.Status == "zero_matches" {
		add("Matching Pods", 0, "Compare the Service selector with the intended workload template.")
	}
	if d.UnscheduledPods > 0 {
		add("Unscheduled Pods", d.UnscheduledPods, "Check scheduling warnings and scheduling constraints.")
	}
	if n := d.Regular.Waiting["CrashLoopBackOff"] + d.Init.Waiting["CrashLoopBackOff"]; n > 0 {
		add("Containers in crash backoff", n, "Compare previous terminations with restart counts.")
	}
	images := 0
	for _, reason := range []string{"ImagePullBackOff", "ErrImagePull", "InvalidImageName"} {
		images += d.Regular.Waiting[reason] + d.Init.Waiting[reason]
	}
	if images > 0 {
		add("Containers waiting for images", images, "Check the intended image reference and related pull warnings.")
	}
	if n := d.Regular.Terminated["OOMKilled"] + d.Init.Terminated["OOMKilled"]; n > 0 {
		add("Current OOMKilled containers", n, "Compare memory limits with available usage observations.")
	}
	if d.AffectedPods > 0 {
		add("Pods with waiting or failed containers", d.AffectedPods, "Compare current container states and restart counts across reads.")
	}
	if d.StalledDeployments > 0 {
		add("Deployments past progress deadline", d.StalledDeployments, "Check the latest rollout conditions and available replicas.")
	}
	if r.Selection.Unready > 0 {
		add("Active unready Pods", r.Selection.Unready, "Review readiness conditions and related warnings.")
	}
	e := r.EndpointSlices
	if e.Status == "all_unready" || e.Status == "empty" || e.Status == "no_slices" {
		add("Ready endpoints observed", 0, "Compare endpoint readiness with the Pod selection.")
	}
	var missingPorts, unknownPorts int
	for _, p := range r.NamedPorts {
		if p.Missing > 0 {
			missingPorts++
		}
		if p.Unknown > 0 {
			unknownPorts++
		}
	}
	if missingPorts > 0 {
		add("Service ports missing named targets", missingPorts, "Check the Service target port name and protocol against Pod container ports.")
	}
	if d.MissingStatusPods > 0 {
		add("Pods missing container evidence", d.MissingStatusPods, "Repeat after container status becomes available.")
	}
	if unknownPorts > 0 {
		add("Service ports with unverified named targets", unknownPorts, "Check Pod container port definitions.")
	}
	if r.Events != nil && r.Events.Warnings > 0 {
		add("Related warning records", r.Events.Warnings, "Check whether the warning categories agree with current symptoms.")
	}
	if n := d.Regular.Previous["OOMKilled"] + d.Init.Previous["OOMKilled"]; n > 0 {
		add("Previously OOMKilled containers", n, "Check memory limits and restart history before inferring current pressure.")
	}
}

func counts(m map[string]int) string {
	var values []string
	for _, k := range slices.Sorted(maps.Keys(m)) {
		values = append(values, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(values, ", ")
}

func diagnosticText(r inspection) string {
	var b strings.Builder
	if d := r.Diagnosis; d != nil {
		describe := func(name string, h kubemask.ContainerHealth) {
			fmt.Fprintf(&b, "%s  %d observed, %d ready, %d unready, %d unknown, %d restarts\n", name, h.Observed, h.Ready, h.Unready, h.Unknown, h.Restarts)
			for _, state := range []struct {
				name   string
				values map[string]int
			}{{"Waiting", h.Waiting}, {"Terminated", h.Terminated}, {"Previous termination", h.Previous}} {
				if len(state.values) > 0 {
					fmt.Fprintf(&b, "  %s  %s\n", state.name, counts(state.values))
				}
			}
		}
		describe("Containers", d.Regular)
		describe("Init containers", d.Init)
		if d.UnknownRollouts > 0 {
			fmt.Fprintf(&b, "Deployment progress unknown for %d matching deployments\n", d.UnknownRollouts)
		}
		for _, f := range r.Findings {
			fmt.Fprintf(&b, "%s  %d. %s\n", f.Evidence, f.Count, f.Next)
		}
	}
	if e := r.EKS; e != nil {
		fmt.Fprintf(&b, "EKS context  %s\n", e.Status)
		line := func(name string, h eks.Health) {
			fmt.Fprintf(&b, "  %s  %s", name, h.Status)
			if len(h.Issues) > 0 {
				fmt.Fprintf(&b, "  %s", counts(h.Issues))
			}
			b.WriteByte('\n')
		}
		if e.Cluster != nil {
			line("Cluster", *e.Cluster)
			fmt.Fprintf(&b, "Managed add-ons  %s\n", e.AddonStatus)
			for _, name := range slices.Sorted(maps.Keys(e.Addons)) {
				line(name, e.Addons[name])
			}
		}
		if g := e.NodeGroups; g != nil {
			fmt.Fprintf(&b, "Node groups  %s, %d of %d assigned Nodes linked\n", g.Status, g.LinkedNodes, g.AssignedNodes)
			for i, h := range g.Groups {
				line(fmt.Sprintf("Group %d", i+1), h)
			}
		}
	}
	if r.Privacy != "" {
		fmt.Fprintf(&b, "Privacy  %s\n", r.Privacy)
	}
	return b.String()
}
