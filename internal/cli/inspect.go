package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/wonderg/kubemask/internal/eks"
	"github.com/wonderg/kubemask/internal/kube"
	"github.com/wonderg/kubemask/pkg/kubemask"
)

func inspectCommand(file *string, opts *kubemask.Options) *cobra.Command {
	var live, fail, diagnose bool
	var aws eks.Options
	var options kube.CollectOptions
	var contextName, format string
	var repeat time.Duration
	c := &cobra.Command{
		Use:     "inspect [FILE]",
		Short:   "Check Service selection, endpoints and workload health locally",
		Example: "  kubemask inspect examples/input.yaml",
		Args:    cobra.MaximumNArgs(1),
	}
	f := c.Flags()
	// Shadow the inherited flag so inspect can reject it without advertising it.
	f.StringVar(&opts.Pod, "pod", "", "")
	f.Lookup("pod").Hidden = true
	f.StringVarP(&format, "output", "o", "text", "text or json")
	f.BoolVar(&fail, "fail-on-zero", false, "exit nonzero after reporting zero selector matches")
	f.BoolVar(&live, "live", false, "read a named Service and namespace Pods using kubectl")
	f.StringVar(&contextName, "context", "", "explicit kubectl context for --live")
	f.DurationVar(&repeat, "repeat-after", 0, "repeat live collection once after 1s to 1m and compare aggregate evidence")
	f.BoolVar(&options.Workloads, "workloads", false, "also list workload templates and ReplicaSets with --live")
	f.BoolVar(&options.Endpoints, "endpoints", false, "also list Service EndpointSlices with --live")
	f.BoolVar(&options.Events, "events", false, "summarize related Kubernetes Warning Events with --live")
	f.BoolVar(&diagnose, "diagnose", false, "explain backend health from supplied or live container status")
	f.BoolVar(&aws.Enabled, "eks", false, "also read AWS EKS cluster and managed add-on health with --live")
	f.StringVar(&aws.Profile, "aws-profile", "", "explicit AWS profile for --eks")
	f.StringVar(&aws.Region, "aws-region", "", "explicit AWS region for --eks")
	f.StringVar(&aws.Cluster, "eks-cluster", "", "explicit EKS cluster name for --eks")
	f.BoolVar(&aws.NodeGroups, "eks-nodegroups", false, "also read assigned Nodes and linked managed groups with --eks")
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if format != "text" && format != "json" {
			return errors.New("choose --output text or json")
		}
		if opts.Pod != "" {
			return errors.New("inspect compares all supplied Pods, omit --pod")
		}
		if err := aws.Validate(live); err != nil {
			return err
		}
		inspect := kubemask.InspectWith
		if diagnose || aws.Enabled {
			inspect = kubemask.DiagnoseWith
		}
		var report inspection
		var err error
		if live {
			if opts.Namespace != "" {
				return errors.New("do not combine --namespace with --live: use --service namespace/name")
			}
			if *file != "" || len(args) != 0 {
				return errors.New("do not combine --live and file input")
			}
			options.Diagnose = diagnose || aws.Enabled
			options.Nodes = aws.NodeGroups
			if f.Changed("repeat-after") && (repeat < time.Second || repeat > time.Minute) {
				return errors.New("choose --repeat-after between 1s and 1m")
			}
			report, err = collectReports(cmd.Context(), repeat, func() (inspection, error) {
				collection, err := kube.Collect(cmd.Context(), contextName, opts.Service, options)
				if err != nil {
					return inspection{}, err
				}
				r, err := inspect(collection.Input, *opts)
				if err != nil {
					return inspection{}, err
				}
				r.Scope = "namespace_reads"
				if r.Templates.Status == "not_supplied" {
					r.Templates.Status = collection.Templates
				}
				if r.EndpointSlices.Status == "not_supplied" {
					r.EndpointSlices.Status = collection.Slices
				}
				snapshot := inspection{Report: r, Events: collection.Events}
				if aws.Enabled {
					snapshot.EKS = eks.Inspect(cmd.Context(), aws, contextName, collection.Nodes)
				}
				snapshot.explain()
				return snapshot, nil
			})
			if err != nil {
				return err
			}
		} else {
			if contextName != "" || options != (kube.CollectOptions{}) || f.Changed("repeat-after") {
				return errors.New("collector flags require --live")
			}
			filename, err := inputFile(*file, args)
			if err != nil {
				return err
			}
			in, closeInput, err := openInput(filename, cmd.InOrStdin())
			if err != nil {
				return err
			}
			defer closeInput()
			report.Report, err = inspect(in, *opts)
			if err != nil {
				return err
			}
			report.explain()
		}
		out := cmd.OutOrStdout()
		if format == "json" {
			err = json.NewEncoder(out).Encode(report)
		} else {
			err = printReport(out, report)
		}
		if err != nil {
			return err
		}
		if fail && report.Selection.Status == "zero_matches" {
			return errors.New("no matching Pods")
		}
		return nil
	}
	return c
}

func inputFile(file string, args []string) (string, error) {
	if len(args) == 1 {
		if file != "" {
			return "", errors.New("pass a file path or --file, not both")
		}
		file = args[0]
	}
	if file == "" {
		return "", errors.New("provide a YAML or JSON file or - for stdin")
	}
	return file, nil
}

func openInput(file string, stdin io.Reader) (io.Reader, func(), error) {
	if file == "-" {
		return stdin, func() {}, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, errors.New("cannot open manifest")
	}
	// Read-only input. The manifest reader reports any read failure.
	return f, func() { _ = f.Close() }, nil
}

// Timestamps and comparison metadata apply only to live reads. Compare
// aggregated evidence, never the timestamps or raw object identities.
type inspection struct {
	kubemask.Report
	Findings    []finding          `json:"findings,omitempty"`
	EKS         *eks.Report        `json:"eks,omitempty"`
	Privacy     string             `json:"privacy,omitempty"`
	Events      *kube.EventSummary `json:"events,omitempty"`
	CollectedAt []string           `json:"collectedAt,omitempty"`
	Comparison  string             `json:"comparison,omitempty"`
}

func collectReports(ctx context.Context, repeat time.Duration, read func() (inspection, error)) (inspection, error) {
	first, err := read()
	if err != nil {
		return inspection{}, err
	}
	start := time.Now().UTC().Format(time.RFC3339)
	if repeat == 0 {
		first.CollectedAt = []string{start}
		return first, nil
	}
	select {
	case <-ctx.Done():
		return inspection{}, ctx.Err()
	case <-time.After(repeat):
	}
	last, err := read()
	if err != nil {
		return inspection{}, err
	}
	result := last
	result.CollectedAt = []string{start, time.Now().UTC().Format(time.RFC3339)}
	result.Comparison = "unchanged"
	if !reflect.DeepEqual(first, last) {
		result.Comparison = "changed"
	}
	return result, nil
}

func printReport(out io.Writer, r inspection) error {
	s, c, t, e := r.Selection, r.Candidates, r.Templates, r.EndpointSlices
	text := fmt.Sprintf("Selection  %s (%s) — %d matching / %d Pods\n", s.Status, r.Scope, s.Matched, s.PodsExamined)
	if len(r.CollectedAt) > 0 {
		text += "Collected  " + strings.Join(r.CollectedAt, ", ") + "\n"
	}
	if r.Comparison != "" {
		text += "Aggregate evidence " + r.Comparison + " across reads. Showing the latest result.\n"
	}
	if s.Matched > 0 {
		text += fmt.Sprintf("Pods       %d active and ready, %d active and unready, %d unknown readiness, %d inactive\n", s.Ready, s.Unready, s.Unknown, s.Inactive)
	}
	if s.Status == "zero_matches" {
		text += fmt.Sprintf("Candidates %d one value, %d one missing key, %d multiple differences\nDefault reproduction  %s\n", c.OneValue, c.OneMissingKey, c.Multiple, r.Reproduction)
		if r.Reproduction == "available" && c.OneValue > 1 {
			text += fmt.Sprintf("           %d Pods share the eligible label pattern. The example uses one of them.\n", c.OneValue)
		}
		if c.NearestGroups > 1 {
			text += fmt.Sprintf("Nearest    %d similarity groups tie at distance %d. Confirm which workload the Service should select.\n", c.NearestGroups, c.Nearest)
		} else if c.Ties > 1 && r.Reproduction != "available" {
			text += fmt.Sprintf("Nearest    %d Pods share the nearest label pattern. Confirm the intended workload.\n", c.Ties)
		}
		var list strings.Builder
		for i, g := range c.Groups {
			fmt.Fprintf(&list, "Similarity group %d    Pods %d, controller references %d, unresolved owners %d, missing keys %d, differing values %d\n", i+1, g.Pods, g.Controllers, g.Unresolved, g.Missing, g.Different)
		}
		text += list.String()
	}
	text += fmt.Sprintf("Templates  %s", t.Status)
	if t.Status == "observed" {
		text += fmt.Sprintf(" — %d matching, %d scaled to zero, %d unknown replica counts, %d DaemonSets", t.Matching, t.ScaledToZero, t.UnknownReplicas, t.DaemonSets)
	}
	text += "\nEndpointSlices  " + e.Status
	if e.Count > 0 {
		text += fmt.Sprintf(" — %d ready, %d unready, %d unknown, %d serving, %d terminating, publishNotReadyAddresses=%t", e.Ready, e.Unready, e.Unknown, e.Serving, e.Terminating, e.PublishNotReady)
	}
	text += "\n"
	if events := r.Events; events != nil {
		text += "Events     " + events.Status
		if events.Status == "observed" {
			text += fmt.Sprintf(" — %d warning record", events.Warnings)
			if events.Warnings != 1 {
				text += "s"
			}
			for _, reason := range slices.Sorted(maps.Keys(events.Reasons)) {
				text += fmt.Sprintf("  %s=%d", reason, events.Reasons[reason])
			}
		}
		text += "\n"
	}
	for _, p := range r.NamedPorts {
		text += fmt.Sprintf("Named target at port index %d (%s)  %d resolved, %d missing, %d unknown Pods, %d matching slice ports\n", p.Index, p.Protocol, p.Resolved, p.Missing, p.Unknown, p.SlicePorts)
	}
	switch {
	case t.AllScaledToZero && s.Status == "zero_matches":
		text += "Confirm the intended replica count before considering label changes.\n"
	case r.Scope == "supplied_objects" && s.Status == "zero_matches" && s.PodsExamined == 0:
		text += "No Pods from the Service namespace were supplied. Include all Pods in that namespace before comparing labels.\n"
	case s.Status == "zero_matches":
		text += "Check workload intent and the completeness of the Pod set before choosing a candidate.\n"
	case s.Status == "matched":
		text += "Label matching alone cannot establish connectivity. Check endpoint readiness and ports.\n"
	default:
		text += "Pod selector comparison does not apply to this Service.\n"
	}
	text += diagnosticText(r)
	_, err := io.WriteString(out, text)
	return err
}
