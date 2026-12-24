package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// All objects are invented. The first Service selector lags behind the rollout.
// The second read switches the selector without changing the Pod observations.
const rolloutKubectl = `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FIXTURES/requests"
[ "$4" = get ] || exit 1
case "$5" in
 service|pods|deployments.apps|statefulsets.apps|daemonsets.apps|replicasets.apps|endpointslices.discovery.k8s.io|events) ;;
 *) exit 1 ;;
esac
if [ "$5" = "$DENY" ]; then
 echo "forbidden: fiction-access-detail" >&2
 exit 1
fi
if [ "$5" = service ]; then
 if [ -f "$FIXTURES/switched" ]; then
  exec /bin/cat "$FIXTURES/green"
 fi
 : > "$FIXTURES/switched"
fi
exec /bin/cat "$FIXTURES/$5"
`

func rolloutFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("FIXTURES", dir)
	data, err := os.ReadFile("testdata/rollout.json")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		APIVersion string            `json:"apiVersion"`
		Kind       string            `json:"kind"`
		Items      []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	// Cross the collector's 250-item chunk size. Place the matching Pods last
	// in the combined kubectl response and give unrelated Pods noisy status.
	var background []json.RawMessage
	for i := range 250 {
		background = append(background, json.RawMessage(fmt.Sprintf(`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"fiction-job-%d","namespace":"fiction-lab","labels":{"app":"fiction-batch","track":"fiction-other"}},"status":{"containerStatuses":[{"restartCount":42,"state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}`, i)))
	}
	list.Items = append(background, list.Items...)
	input, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	resources := map[string]string{"Pod": "pods", "Deployment": "deployments.apps", "ReplicaSet": "replicasets.apps", "EndpointSlice": "endpointslices.discovery.k8s.io", "Event": "events"}
	groups := map[string][]json.RawMessage{"statefulsets.apps": {}, "daemonsets.apps": {}}
	for _, item := range list.Items {
		var obj struct{ Kind string }
		if err := json.Unmarshal(item, &obj); err != nil {
			t.Fatal(err)
		}
		if obj.Kind == "Service" {
			write("service", item)
			write("green", []byte(strings.Replace(string(item), "fiction-blue", "fiction-green", 1)))
			continue
		}
		path, ok := resources[obj.Kind]
		if !ok {
			t.Fatalf("unhandled fixture kind %q", obj.Kind)
		}
		groups[path] = append(groups[path], item)
	}
	for name, items := range groups {
		list.Items = items
		b, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		write(name, b)
	}
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(rolloutKubectl), 0700); err != nil {
		t.Fatal(err)
	}
	return dir, string(input)
}

func checkRolloutPrivacy(t *testing.T, text string) {
	t.Helper()
	for _, marker := range []string{"fiction-", "fiction_token", "registry.example.invalid", "owner@example.invalid", "192.0.2.", "2001:db8:"} {
		if strings.Contains(strings.ToLower(text), marker) {
			t.Errorf("fixture marker %q escaped", marker)
		}
	}
}

func TestSyntheticRollout(t *testing.T) {
	for _, tc := range []struct {
		name, deny string
		repeat     bool
	}{
		{"before switch", "", false},
		{"after switch", "", true},
		{"workloads denied", "replicasets.apps", false},
		{"pods denied", "pods", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, input := rolloutFixture(t)
			t.Setenv("DENY", tc.deny)
			args := []string{"inspect", "--live", "--context", "fiction-context", "--service", "fiction-lab/fiction-cart", "--diagnose", "--workloads", "--endpoints", "--events", "--fail-on-zero", "-o", "json"}
			if tc.repeat {
				args = append(args, "--repeat-after", "1s")
			}
			out, diag, err := execute(environment{}, "", args...)
			checkRolloutPrivacy(t, out+diag+fmt.Sprint(err))
			if diag != "" {
				t.Fatal("unexpected diagnostics")
			}
			checkRolloutReads(t, dir, tc.deny == "pods", tc.repeat)
			if tc.deny == "pods" {
				if err == nil || out != "" {
					t.Fatal("failed required read produced a partial report")
				}
				return
			}
			var got inspection
			if e := json.Unmarshal([]byte(out), &got); e != nil {
				t.Fatal(e)
			}
			if got.Selection.PodsExamined != 253 || got.Events == nil || got.Scope != "namespace_reads" {
				t.Fatal("missing collection evidence")
			}
			if !tc.repeat {
				if err == nil || err.Error() != "no matching Pods" || got.Selection.Status != "zero_matches" ||
					got.Reproduction != "available" || got.Candidates.OneValue != 3 ||
					got.Candidates.NearestGroups != 1 || got.Events.Status != "no_warnings" {
					t.Fatal("incorrect zero-match report or exit status")
				}
				if tc.deny != "" {
					if got.Templates.Status != "unavailable" || got.Templates.Examined != 0 || got.EndpointSlices.Count != 2 {
						t.Fatal("optional group partially retained or unrelated evidence lost")
					}
					return
				}
				// The three rollout Pods share one controller. The background
				// jobs form a second, more distant group.
				groups := got.Candidates.Groups
				if len(groups) != 2 || groups[0].Pods != 3 || groups[0].Controllers != 1 ||
					groups[0].Unresolved != 0 || groups[1].Pods != 250 || groups[1].Different != 2 {
					t.Fatal("lost controller ownership")
				}
			} else {
				if err != nil || got.Comparison != "changed" || len(got.CollectedAt) != 2 ||
					got.Selection.Matched != 3 || got.Selection.Ready != 1 || got.Selection.Unready != 1 || got.Selection.Inactive != 1 {
					t.Fatal("repeat did not use latest selection and exit status", err)
				}
				d := got.Diagnosis
				if d == nil || d.AffectedPods != 1 || d.StalledDeployments != 1 ||
					d.Regular.Restarts != 4 || d.Regular.Waiting["CrashLoopBackOff"] != 1 ||
					d.Regular.Previous["OOMKilled"] != 1 || d.Init.Ready != 1 {
					t.Fatal("incorrect rollout diagnosis")
				}
				e := got.EndpointSlices
				if e.IPv4 != 1 || e.IPv6 != 1 || e.SelectedTargets != 3 ||
					e.Ready != 2 || e.Unready != 2 || e.Terminating != 1 || e.Serving != 1 {
					t.Fatal("lost dual-stack endpoint evidence")
				}
				if len(got.NamedPorts) != 1 || got.NamedPorts[0].Resolved != 3 || got.NamedPorts[0].SlicePorts != 2 {
					t.Fatal("lost sidecar port evidence")
				}
				if got.Events.Warnings != 1 || got.Events.Reasons["BackOff"] != 1 || len(got.Events.Reasons) != 1 {
					t.Fatal("counted stale UID or repeated series")
				}
				input = strings.Replace(input, "fiction-blue", "fiction-green", 1)
			}
			// Compare the collector's typed path with the ordinary manifest parser.
			raw, stderr, fail := execute(environment{}, input, "inspect", "-", "--diagnose", "-o", "json")
			checkRolloutPrivacy(t, raw+stderr+fmt.Sprint(fail))
			var file inspection
			if fail != nil || stderr != "" || json.Unmarshal([]byte(raw), &file) != nil {
				t.Fatal("file inspection failed", fail)
			}
			got.Scope = "supplied_objects"
			if !reflect.DeepEqual(got.Report, file.Report) {
				t.Fatal("live and file inspection disagree")
			}
		})
	}
}

func checkRolloutReads(t *testing.T, dir string, podsDenied, repeat bool) {
	t.Helper()
	trace, readErr := os.ReadFile(filepath.Join(dir, "requests"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	// Verify read-only requests and exact filters, including both snapshots.
	var expected []string
	resources := []string{"service", "pods", "deployments.apps", "statefulsets.apps", "daemonsets.apps", "replicasets.apps", "endpointslices.discovery.k8s.io", "events"}
	if podsDenied {
		resources = resources[:2]
	}
	suffix := map[string]string{"service": " fiction-cart", "events": " --field-selector=type=Warning", "endpointslices.discovery.k8s.io": " --selector=kubernetes.io/service-name=fiction-cart"}
	for _, name := range resources {
		expected = append(expected, "--context=fiction-context --namespace=fiction-lab --request-timeout=20s get "+name+" --output=json --chunk-size=250"+suffix[name])
	}
	if repeat {
		expected = append(expected, expected...)
	}
	calls := strings.Split(strings.TrimSpace(string(trace)), "\n")
	slices.Sort(calls)
	slices.Sort(expected)
	if !slices.Equal(calls, expected) {
		t.Fatal("unexpected kubectl requests")
	}
}

func TestSyntheticRolloutRepresentative(t *testing.T) {
	const fixture = "testdata/rollout.json"
	const note = "3 Pods share this label pattern. The example uses one of them.\n"
	env := environment{}
	out, _, err := execute(env, "", "inspect", fixture)
	if err != nil || !strings.Contains(out, "Default reproduction  available") ||
		!strings.Contains(out, "3 Pods share") || strings.Contains(out, "Ambiguous") {
		t.Fatal("expected a single available label pattern", err)
	}
	checkRolloutPrivacy(t, out)

	for _, args := range [][]string{
		{"reproduce", fixture},
		{"ask", fixture, "--masked"},
		{"ask", fixture, "--provider", "openai", "--model", "example"},
		{"chat", fixture, "--compact"},
	} {
		out, diag, err := execute(env, "", args...)
		if err != nil || diag != note || strings.Contains(out, "3 Pods") {
			t.Fatalf("%s should report the shared pattern only on stderr: %v", args[0], err)
		}
		checkRolloutPrivacy(t, out+diag)
	}
	session := filepath.Join(t.TempDir(), "case.key")
	prompt, diag, err := execute(env, "", "chat", fixture, "--session", session)
	if err != nil || diag != note || strings.Contains(prompt, "3 Pods") {
		t.Fatal("chat should keep the count out of the prompt", err)
	}
	checkRolloutPrivacy(t, prompt+diag)
	alias := regexp.MustCompile(`pod-[0-9a-f]{12}`).FindString(prompt)
	answer, diag, err := execute(env, alias, "decode", fixture, "--session", session)
	if err != nil || answer != "fiction-draining\n" || diag != note {
		t.Fatal("decode should name the first Pod and repeat the local notice", err)
	}
}

func TestSyntheticRolloutPrivacy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	env := environment{
		getenv:    func(string) string { t.Fatal("preview looked up credentials"); return "" },
		transport: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("preview attempted to send"); return nil, nil }),
	}
	const fixture = "testdata/rollout.json"
	const pod = "fiction-lab/fiction-retry"
	if out, _, err := execute(env, "", "chat", "../../examples/list.yaml", "--include-missing"); err == nil || out != "" {
		t.Fatal("distinct patterns exported")
	}
	for _, format := range []string{"full", "compact"} {
		t.Run(format, func(t *testing.T) {
			flags := []string{"--pod", pod, "--usage"}
			if format == "compact" {
				flags = append(flags, "--compact")
			}
			key := filepath.Join(dir, format+".key")
			args := append([]string{"chat", fixture, "--session", key}, flags...)
			prompt, diag, err := execute(env, "", args...)
			if err != nil || !strings.Contains(diag, "estimated input=") {
				t.Fatal("chat failed", err)
			}
			checkRolloutPrivacy(t, prompt+diag)
			alias := regexp.MustCompile(`pod-[0-9a-f]{12}`).FindString(prompt)
			if alias == "" {
				t.Fatal("missing Pod alias")
			}
			answer, diag, err := execute(env, alias, "decode", fixture, "--session", key, "--pod", pod)
			if err != nil || answer != "fiction-retry\n" || diag != "" {
				t.Fatal("failed to restore the requested Pod locally")
			}
			for _, name := range []string{"codex", "claude", "openai", "anthropic", "gemini", "ollama"} {
				args := append([]string{"ask", fixture, "--provider", name, "--model", "example"}, flags...)
				out, stats, err := execute(env, "", args...)
				if err != nil || !strings.Contains(out, "Nothing sent") || !strings.Contains(out, "pod-") {
					t.Fatal(name, "missing preview", err)
				}
				checkRolloutPrivacy(t, out+stats)
			}
		})
	}
}
