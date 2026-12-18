package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const mixedHealth = `{"kind":"List","apiVersion":"v1","items":[
{"kind":"Service","apiVersion":"v1","metadata":{"name":"cart","namespace":"lab"},"spec":{"selector":{"app":"web"}}},
{"kind":"Pod","apiVersion":"v1","metadata":{"name":"private-pod","namespace":"lab","labels":{"app":"web"}},"spec":{"containers":[{},{}],"initContainers":[{}]},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"False"}],"containerStatuses":[{"ready":false,"restartCount":3,"state":{"waiting":{"reason":"CrashLoopBackOff","message":"private-data"}},"lastState":{"terminated":{"reason":"OOMKilled"}}},{"ready":false,"restartCount":1,"state":{"waiting":{"reason":"ImagePullBackOff"}}}],"initContainerStatuses":[{"ready":false,"state":{"terminated":{"reason":"Completed","exitCode":0}}}]}},
{"kind":"Pod","apiVersion":"v1","metadata":{"name":"other","namespace":"lab","labels":{"app":"unrelated"}},"status":{"containerStatuses":[{"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}},
{"kind":"Pod","apiVersion":"v1","metadata":{"name":"pending","namespace":"lab","labels":{"app":"web"}},"status":{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","reason":"Unschedulable"}]}},
{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"deploy","namespace":"lab","generation":2},"spec":{"replicas":3,"template":{"metadata":{"labels":{"app":"web"}}}},"status":{"observedGeneration":2,"conditions":[{"type":"Progressing","status":"False","reason":"ProgressDeadlineExceeded"}]}}
]}`

func TestDiagnosis(t *testing.T) {
	out, diag, err := execute(environment{}, mixedHealth, "inspect", "-", "--diagnose", "-o", "json")
	if err != nil || diag != "" || !json.Valid([]byte(out)) || strings.Contains(out, "private") {
		t.Fatal(err, diag, out)
	}
	for _, key := range []string{`"diagnosis"`, `"affectedPods":1`, `"restarts":4`, `"CrashLoopBackOff":1`, `"ImagePullBackOff":1`, `"OOMKilled":1`, `"Completed":1`, `"unscheduledPods":1`, `"stalledDeployments":1`, `"privacy"`} {
		if !strings.Contains(out, key) {
			t.Fatal(key, out)
		}
	}
	out, diag, err = execute(environment{}, mixedHealth, "inspect", "-", "--diagnose")
	if err != nil || diag != "" || strings.Contains(out, "private") || !strings.Contains(out, "CrashLoopBackOff") || !strings.Contains(out, "OOMKilled") {
		t.Fatal(err, diag, out)
	}
}

func TestLiveEKS(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "calls")
	t.Setenv("TRACE", trace)
	t.Setenv("PATH", dir)
	for cmd, body := range map[string]string{
		"kubectl": `#!/bin/sh
echo "k $*" >> "$TRACE"
case "$*" in
 *"config view"*) echo https://private-cluster.example;;
 *"get node "*) echo '{"kind":"Node","metadata":{"name":"private-node","labels":{"eks.amazonaws.com/nodegroup":"private-group"}}}';;
 *"get service "*) echo '{"kind":"Service","apiVersion":"v1","metadata":{"name":"cart","namespace":"lab"},"spec":{"selector":{"app":"web"}}}';;
 *"get pods "*) echo '{"kind":"List","items":[{"kind":"Pod","apiVersion":"v1","metadata":{"namespace":"lab","name":"private-pod","labels":{"app":"web"}},"spec":{"nodeName":"private-node","containers":[{}]},"status":{"conditions":[{"type":"Ready","status":"True"}],"containerStatuses":[{"ready":true,"restartCount":1,"state":{"running":{}},"lastState":{"terminated":{"reason":"OOMKilled","message":"private-data"}}}]}}]}';;
 *) exit 5;;
esac`,
		"aws": `#!/bin/sh
echo "aws $*" >> "$TRACE"
case "$MODE" in
 denied) echo 'AccessDeniedException private-data' >&2;exit 1;;
 expired) echo 'ExpiredTokenException private-data' >&2;exit 1;;
 region) echo 'UnrecognizedClientException private-data' >&2;exit 1;;
 mismatch) echo '{"cluster":{"endpoint":"https://other.example","status":"ACTIVE"}}';exit;;
esac
case "$*" in
 *"eks describe-cluster "*) echo '{"cluster":{"endpoint":"https://private-cluster.example","status":"ACTIVE","health":{"issues":[]}}}';;
 *"eks list-addons "*) if [ "$MODE" = partial ];then echo 'AccessDeniedException private-data' >&2;exit 1;fi
 case "$*" in
 *"--next-token"*) echo '{"addons":["private-addon","coredns"]}';;
 *) echo '{"addons":["vpc-cni"],"nextToken":"page2"}';;
 esac;;
 *"eks describe-addon "*coredns*) echo '{"addon":{"addonName":"coredns","status":"ACTIVE","health":{"issues":[]}}}';;
 *"eks describe-addon "*vpc-cni*) echo '{"addon":{"addonName":"vpc-cni","status":"DEGRADED","health":{"issues":[{"code":"InsufficientNumberOfReplicas","message":"private-message"},{"code":"private-code"}]}}}';;
 *"eks describe-nodegroup "*private-group*) echo '{"nodegroup":{"nodegroupName":"private-group","status":"ACTIVE","health":{"issues":[]}}}';;
 *) exit 3;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(dir, cmd), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	base := []string{"inspect", "--live", "--context", "lab", "--service", "lab/cart", "--diagnose", "-o", "json"}
	flags := []string{"--eks", "--aws-profile", "private-profile", "--aws-region", "us-east-1", "--eks-cluster", "private-cluster", "--eks-nodegroups"}
	for _, args := range [][]string{{"inspect", "-", "--eks"}, append(base, "--eks"), append(base, "--aws-region", "us-east-1"), append(base, "--eks-nodegroups")} {
		if _, _, err := execute(environment{}, "", args...); err == nil {
			t.Fatal(args)
		}
	}
	for mode, want := range map[string]string{"off": "", "ok": "observed", "denied": "denied", "expired": "expired", "region": "invalid_token", "mismatch": "context_mismatch"} {
		t.Setenv("MODE", mode)
		if err := os.WriteFile(trace, nil, 0600); err != nil {
			t.Fatal(err)
		}
		args := base
		if mode != "off" {
			args = append(args, flags...)
		}
		out, diag, err := execute(environment{}, "", args...)
		if err != nil || diag != "" || !json.Valid([]byte(out)) || strings.Contains(out, "private") || !strings.Contains(out, `"affectedPods":0`) || !strings.Contains(out, "OOMKilled") {
			t.Fatal(mode, err, diag, out)
		}
		b, err := os.ReadFile(trace)
		if err != nil {
			t.Fatal(err)
		}
		calls := string(b)
		if mode == "off" && (strings.Contains(calls, "aws ") || strings.Contains(calls, "config view") || strings.Contains(out, `"eks"`)) {
			t.Fatal(calls, out)
		}
		if mode != "off" && !strings.Contains(out, `"status":"`+want+`"`) {
			t.Fatal(mode, out)
		}
		if mode != "ok" && (strings.Contains(calls, "get node") || strings.Contains(calls, "list-addons")) {
			t.Fatal(calls)
		}
		if mode == "ok" {
			for _, key := range []string{"DEGRADED", "InsufficientNumberOfReplicas", "coredns", "nodeGroups", "not_managed"} {
				if !strings.Contains(out, key) {
					t.Fatal(key, out, calls)
				}
			}
			if strings.Count(calls, "get node ") != 1 || strings.Count(calls, "eks describe-nodegroup ") != 1 || strings.Contains(calls, "private-addon") {
				t.Fatal(calls)
			}
		}
	}
	for _, mode := range []string{"ok", "partial"} {
		t.Setenv("MODE", mode)
		if err := os.WriteFile(trace, nil, 0600); err != nil {
			t.Fatal(err)
		}
		textArgs := append(base[:len(base)-2:len(base)-2], flags[:len(flags)-1]...)
		if mode == "ok" {
			textArgs = append(textArgs, "--eks-nodegroups")
		}
		out, diag, err := execute(environment{}, "", textArgs...)
		if err != nil || diag != "" || strings.Contains(out, "private") || !strings.Contains(out, "1 active and ready") || !strings.Contains(out, "EKS context  observed") {
			t.Fatal(err, diag, out)
		}
		if mode == "ok" && (!strings.Contains(out, "vpc-cni  DEGRADED") || !strings.Contains(out, "Group 1  ACTIVE")) {
			t.Fatal(out)
		}
		if mode == "partial" {
			b, err := os.ReadFile(trace)
			if err != nil || strings.Contains(string(b), "get node ") || !strings.Contains(out, "Managed add-ons  denied") || strings.Contains(out, "not_managed") {
				t.Fatal(err, string(b), out)
			}
		}
	}
}

func TestDiagnosticFindings(t *testing.T) {
	for _, tc := range []struct{ input, want, exclude string }{
		{mixedHealth, "Containers in crash backoff", "private"},
		{mixedHealth, "Containers waiting for images", "private"},
		{strings.Replace(mixedHealth, "ImagePullBackOff", "private-reason", 1), "Other=1", "Containers waiting for images"},
		{strings.Replace(mixedHealth, `"observedGeneration":2`, `"observedGeneration":1`, 1), "Deployment progress unknown", "past progress deadline"},
		{strings.Replace(mixedHealth, `"waiting":{"reason":"CrashLoopBackOff"`, `"terminated":{"exitCode":137,"reason":"OOMKilled"`, 1), "Current OOMKilled containers", "Containers in crash backoff"},
	} {
		out, diag, err := execute(environment{}, tc.input, "inspect", "-", "--diagnose")
		if err != nil || diag != "" || !strings.Contains(out, tc.want) || strings.Contains(out, tc.exclude) || strings.Contains(out, "private") {
			t.Fatal(err, out)
		}
	}
	out, _, err := execute(environment{}, "", "inspect", "../../examples/list.yaml", "--diagnose", "--fail-on-zero")
	if err == nil || !strings.Contains(out, "Matching templates scaled to zero") {
		t.Fatal(err, out)
	}
}

func TestDiagnoseNoSuppliedPods(t *testing.T) {
	const service = `{"kind":"Service","apiVersion":"v1","metadata":{"name":"cart","namespace":"lab"},"spec":{"selector":{"app":"web"}}}`
	pod := func(namespace, app string) string {
		return `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"pod","namespace":"` + namespace + `","labels":{"app":"` + app + `"}},"spec":{"containers":[{}]}}`
	}
	list := func(items ...string) string {
		return `{"kind":"List","apiVersion":"v1","items":[` + strings.Join(items, ",") + `]}`
	}
	noPods := "Pods supplied from the Service namespace  0. Include all Pods in the Service namespace in the input before comparing labels."
	for _, tc := range []struct{ name, input, want, exclude string }{
		{"service alone", list(service), noPods, "Compare the Service selector"},
		{"pod in another namespace", list(service, pod("other", "web")), noPods, "Compare the Service selector"},
		{"same-namespace mismatch", list(service, pod("lab", "other")), "Matching Pods  0. Compare the Service selector", "Pods supplied from the Service namespace"},
		{"selectorless", list(strings.Replace(service, `"spec":{"selector":{"app":"web"}}`, `"spec":{}`, 1)), "Pod selector comparison does not apply", "Pods supplied from the Service namespace"},
		{"external name", list(strings.Replace(service, `"spec":{`, `"spec":{"type":"ExternalName",`, 1)), "Pod selector comparison does not apply", "Pods supplied from the Service namespace"},
	} {
		out, diag, err := execute(environment{}, tc.input, "inspect", "-", "--diagnose")
		if err != nil || diag != "" || !strings.Contains(out, tc.want) || strings.Contains(out, tc.exclude) {
			t.Fatal(tc.name, err, diag, out)
		}
	}
	// The selection status, JSON shape and --fail-on-zero behavior are unchanged.
	out, diag, err := execute(environment{}, list(service), "inspect", "-", "--diagnose", "--fail-on-zero", "-o", "json")
	if err == nil || diag != "" || !json.Valid([]byte(out)) ||
		!strings.Contains(out, `"status":"zero_matches"`) || !strings.Contains(out, `"podsExamined":0`) ||
		!strings.Contains(out, `"evidence":"Pods supplied from the Service namespace"`) {
		t.Fatal(err, diag, out)
	}
	// Without --diagnose, the text report explains the empty input too.
	out, diag, err = execute(environment{}, list(service), "inspect", "-")
	if err != nil || diag != "" || !strings.Contains(out, "No Pods from the Service namespace were supplied.") {
		t.Fatal(err, diag, out)
	}
}

func TestDiagnoseNamedTargetPorts(t *testing.T) {
	manifest := func(ports, pods string) string {
		return `{"kind":"List","apiVersion":"v1","items":[` +
			`{"kind":"Service","apiVersion":"v1","metadata":{"name":"private-svc","namespace":"private-ns"},"spec":{"selector":{"app":"web"},"ports":` + ports + `}},` +
			pods + `]}`
	}
	pod := func(name, spec string) string {
		return `{"kind":"Pod","apiVersion":"v1","metadata":{"name":"` + name + `","namespace":"private-ns","labels":{"app":"web"}},"spec":` + spec + `,"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}`
	}
	httpSvc := `[{"name":"web","port":80,"targetPort":"http"}]`
	udpSvc := `[{"name":"web","port":80,"protocol":"UDP","targetPort":"http"}]`
	multiSvc := `[{"name":"web","port":80,"targetPort":"http"},{"name":"rpc","port":90,"targetPort":"grpc"}]`
	httpPod := pod("private-pod-http", `{"containers":[{"name":"app","ports":[{"name":"http","containerPort":8080}]}]}`)
	otherPod := pod("private-pod-other", `{"containers":[{"name":"app","ports":[{"name":"metrics","containerPort":9090}]}]}`)
	emptyPod := pod("private-pod-empty", `{}`)

	type wantFinding struct {
		evidence string
		count    int
		next     string
	}

	for _, tc := range []struct {
		name         string
		input        string
		wantFindings []wantFinding
		avoid        []string
	}{
		{
			name:         "missing named target",
			input:        manifest(httpSvc, otherPod),
			wantFindings: []wantFinding{{evidence: "Service ports missing named targets", count: 1, next: "Check the Service target port name and protocol against Pod container ports."}},
			avoid:        []string{"Service ports with unverified named targets"},
		},
		{
			name:         "partially resolved target",
			input:        manifest(httpSvc, httpPod+","+otherPod),
			wantFindings: []wantFinding{{evidence: "Service ports missing named targets", count: 1}},
			avoid:        []string{"Service ports with unverified named targets"},
		},
		{
			name:         "protocol mismatch",
			input:        manifest(udpSvc, httpPod),
			wantFindings: []wantFinding{{evidence: "Service ports missing named targets", count: 1}},
			avoid:        []string{"Service ports with unverified named targets"},
		},
		{
			name:         "missing container spec",
			input:        manifest(httpSvc, emptyPod),
			wantFindings: []wantFinding{{evidence: "Service ports with unverified named targets", count: 1, next: "Check Pod container port definitions."}},
			avoid:        []string{"Service ports missing named targets"},
		},
		{
			name:  "resolved target",
			input: manifest(httpSvc, httpPod),
			avoid: []string{"Service ports missing named targets", "Service ports with unverified named targets"},
		},
		{
			name:         "multiple missing ports",
			input:        manifest(multiSvc, otherPod),
			wantFindings: []wantFinding{{evidence: "Service ports missing named targets", count: 2}},
			avoid:        []string{"Service ports with unverified named targets"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			textOut, diag, err := execute(environment{}, tc.input, "inspect", "-", "--diagnose")
			if err != nil || diag != "" {
				t.Fatalf("unexpected text execute error: err=%v diag=%q\n%s", err, diag, textOut)
			}
			if strings.Contains(textOut, "private") {
				t.Fatalf("leaked private marker in text output:\n%s", textOut)
			}
			lines := strings.Split(textOut, "\n")
			for _, want := range tc.wantFindings {
				countStr := strconv.Itoa(want.count)
				matchedLine := false
				for _, line := range lines {
					if idx := strings.Index(line, want.evidence); idx >= 0 {
						rest := strings.TrimSpace(line[idx+len(want.evidence):])
						if strings.HasPrefix(rest, countStr+".") {
							matchedLine = true
							break
						}
					}
				}
				if !matchedLine {
					t.Fatalf("missing %q (count %d) in text output:\n%s", want.evidence, want.count, textOut)
				}
				if want.next != "" && !strings.Contains(textOut, want.next) {
					t.Fatalf("missing %q in text output:\n%s", want.next, textOut)
				}
			}
			for _, avoid := range tc.avoid {
				if strings.Contains(textOut, avoid) {
					t.Fatalf("unexpected %q in text output:\n%s", avoid, textOut)
				}
			}

			jsonOut, diag, err := execute(environment{}, tc.input, "inspect", "-", "--diagnose", "-o", "json")
			if err != nil || diag != "" {
				t.Fatalf("unexpected json execute error: err=%v diag=%q\n%s", err, diag, jsonOut)
			}
			if strings.Contains(jsonOut, "private") {
				t.Fatalf("leaked private marker in json output:\n%s", jsonOut)
			}
			var decoded struct {
				Findings []struct {
					Evidence string `json:"evidence"`
					Count    int    `json:"count"`
					Next     string `json:"nextCheck"`
				} `json:"findings"`
			}
			if err := json.Unmarshal([]byte(jsonOut), &decoded); err != nil {
				t.Fatalf("unmarshal json output: %v\n%s", err, jsonOut)
			}
			for _, want := range tc.wantFindings {
				found := false
				for _, f := range decoded.Findings {
					if f.Evidence == want.evidence && f.Count == want.count && (want.next == "" || f.Next == want.next) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("missing finding %+v in json output:\n%s", want, jsonOut)
				}
			}
			for _, avoid := range tc.avoid {
				for _, f := range decoded.Findings {
					if f.Evidence == avoid {
						t.Fatalf("unexpected finding %q in json output:\n%s", avoid, jsonOut)
					}
				}
			}
		})
	}

	t.Run("plain inspect unchanged", func(t *testing.T) {
		plainOut, diag, err := execute(environment{}, manifest(httpSvc, otherPod), "inspect", "-")
		if err != nil || diag != "" {
			t.Fatalf("unexpected plain inspect error: err=%v diag=%q\n%s", err, diag, plainOut)
		}
		if strings.Contains(plainOut, "Service ports missing named targets") {
			t.Fatalf("unexpected diagnosis finding in plain inspect output:\n%s", plainOut)
		}
	})
}
