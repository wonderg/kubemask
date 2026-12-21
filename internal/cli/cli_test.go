package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
)

const sample = "../../examples/input.yaml"

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func execute(env environment, stdin string, args ...string) (string, string, error) {
	c := newCommand(env)
	var out, diagnostics bytes.Buffer
	c.SetArgs(args)
	c.SetIn(strings.NewReader(stdin))
	c.SetOut(&out)
	c.SetErr(&diagnostics)
	err := c.Execute()
	return out.String(), diagnostics.String(), err
}

func TestBuildVersion(t *testing.T) {
	want, _, err := execute(environment{}, "", "--version")
	if err != nil {
		t.Fatal(err)
	}
	const revision = "1234567890abcdef1234567890abcdef12345678"
	for _, tc := range []struct {
		name      string
		buildInfo *debug.BuildInfo
		details   string
	}{
		{"missing build info", nil, ""},
		{"missing VCS metadata", &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "GOOS", Value: "linux"}}}, ""},
		{"clean checkout", &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: revision},
			{Key: "vcs.modified", Value: "false"},
		}}, "VCS revision: " + revision + "\nVCS modified: false\n"},
		{"modified checkout", &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: revision},
			{Key: "vcs.modified", Value: "true"},
		}}, "VCS revision: " + revision + "\nVCS modified: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := environment{buildInfo: tc.buildInfo}
			out, stderr, err := execute(env, "", "version")
			if err != nil || stderr != "" || out != want+tc.details {
				t.Fatalf("version got %q with stderr %q and error %v, want %q", out, stderr, err, want+tc.details)
			}
			out, stderr, err = execute(env, "", "--version")
			if err != nil || stderr != "" || out != want {
				t.Fatalf("--version got %q with stderr %q and error %v, want %q", out, stderr, err, want)
			}
		})
	}
}

func checkPrivate(t *testing.T, data string) {
	t.Helper()
	// A random 12-digit hex alias can contain the sample port by chance.
	data = regexp.MustCompile(`(service|ns|pod|key|value)-[0-9a-f]{12}\b`).ReplaceAllString(data, "alias")
	for _, s := range []string{"payments-api", "payments", "checkout-prod", "release:", "sandbox", "7d9c6f84b5", "EXAMPLE_CUSTOMER", "demo-customer", "registry.", "8443", "9443", "test-secret"} {
		if strings.Contains(data, s) {
			t.Fatalf("private marker %q present", s)
		}
	}
}

func TestProviderPreviewsArePrivate(t *testing.T) {
	// Catch accidental client launches without using the developer's installed CLIs.
	t.Setenv("PATH", t.TempDir())
	for _, name := range []string{"openai", "anthropic", "gemini", "deepseek", "ollama", "claude", "codex"} {
		t.Run(name, func(t *testing.T) {
			env := environment{
				getenv: func(string) string { t.Fatal("preview read a credential"); return "" },
				transport: roundTrip(func(*http.Request) (*http.Response, error) {
					t.Fatal("preview attempted a network request")
					return nil, nil
				}),
			}
			out, diagnostics, err := execute(env, "", "ask", sample, "--provider", name, "--model", "example")
			if err != nil || !strings.Contains(out, "Nothing sent") || !strings.Contains(out, "service-") {
				t.Fatal("missing offline preview", err)
			}
			checkPrivate(t, out+diagnostics)
		})
	}
}

func TestUnknownProviderStopsBeforeSend(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	for _, name := range []string{"codex", "claude", "opneai"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("#!/bin/sh\n: > \"$HOME/launched\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	env := environment{
		getenv: func(string) string { t.Fatal("unexpected credential lookup"); return "" },
		transport: roundTrip(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected network request")
			return nil, nil
		}),
	}
	for _, model := range []string{"", "example", "a/b"} {
		args := []string{"ask", sample, "--provider", "opneai", "--send", "--yes"}
		if model != "" {
			args = append(args, "--model", model)
		}
		out, diagnostics, err := execute(env, "", args...)
		if err == nil || !strings.HasPrefix(err.Error(), "unknown provider:") || out != "" || diagnostics != "" {
			t.Fatalf("model %q: got output %q, diagnostics %q, error %v", model, out, diagnostics, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "launched")); !os.IsNotExist(err) {
		t.Fatal("expected no client launch", err)
	}
}

func TestOffline(t *testing.T) {
	for _, args := range [][]string{
		{"ask", sample, "--masked"},
		{"reproduce", "-f", sample},
	} {
		out, _, err := execute(environment{}, "", args...)
		if err != nil || !strings.Contains(out, "service-") {
			t.Fatalf("unexpected result for %q: %v", args, err)
		}
		checkPrivate(t, out)
	}
	data, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := execute(environment{}, string(data), "ask", "-", "--service", "checkout-prod/payments-api", "--pod", "checkout-prod/payments-v2-7d9c6f84b5-k8m2p")
	if err != nil || !strings.Contains(out, "release=payments-v2") {
		t.Fatal(err, out)
	}
}

func TestFilePermissionsAndNoClobber(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "example")
	args := []string{"reproduce", sample, "--out", dir}
	if _, _, err := execute(environment{}, "", args...); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatal("expected only two files")
	}
	for _, file := range []string{"mismatch.yaml", "control.yaml"} {
		name := filepath.Join(dir, file)
		buf, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checkPrivate(t, string(buf))
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("example readable by others")
		}
	}
	if _, _, err := execute(environment{}, "", args...); err == nil {
		t.Fatal("reused an existing directory")
	}
}

func TestSendShowsExactBodyAndDecodesLocally(t *testing.T) {
	var body string
	env := environment{
		getenv: func(string) string { return "test-secret" },
		transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			data, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			body = string(data)
			checkPrivate(t, body)
			svc := regexp.MustCompile(`service-[0-9a-f]{12}`).FindString(body)
			pod := regexp.MustCompile(`pod-[0-9a-f]{12}`).FindString(body)
			msg := fmt.Sprintf(`{"content":[{"type":"text","text":"Compare %s to %s. Leave service-unknown."}]}`, svc, pod)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(msg))}, nil
		}),
	}
	args := []string{"ask", sample, "--provider", "anthropic", "--model", "example", "--send"}
	for _, reply := range []string{"no\n", "yes", ""} {
		if _, _, err := execute(env, reply, args...); err == nil || body != "" {
			t.Fatal("sent without confirmation")
		}
	}
	out, preview, err := execute(env, "yes\n", args...)
	if err != nil || body == "" || !strings.Contains(preview, body) {
		t.Fatalf("preview mismatch: %v", err)
	}
	checkPrivate(t, preview)
	if !strings.Contains(out, "Compare payments-api to payments-v2-7d9c6f84b5-k8m2p. Leave service-unknown.") || !strings.Contains(out, "unverified") {
		t.Fatal(out)
	}
	out, _, err = execute(env, "", append(args, "--yes", "--masked")...)
	if err != nil {
		t.Fatal(err)
	}
	checkPrivate(t, out)
}

func TestAskHTTPErrorHints(t *testing.T) {
	for _, tc := range []struct {
		provider string
		status   int
		want     string
	}{
		{"openai", http.StatusUnauthorized, "OPENAI_API_KEY"},
		{"anthropic", http.StatusNotFound, "--model"},
		{"gemini", http.StatusTooManyRequests, "rate limit"},
		{"ollama", http.StatusServiceUnavailable, "Ollama"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			env := environment{
				getenv: func(string) string { return "private-key" },
				transport: roundTrip(func(*http.Request) (*http.Response, error) {
					res := &http.Response{
						StatusCode: tc.status,
						Body:       io.NopCloser(strings.NewReader("private-body")),
						Header:     make(http.Header),
					}
					res.Header.Set("X-Request-Id", "private-req-id")
					return res, nil
				}),
			}
			_, _, err := execute(env, "", "ask", sample, "--provider", tc.provider, "--model", "example", "--send", "--yes")
			if err == nil {
				t.Fatal("expected error")
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("want %q in %q", tc.want, msg)
			}
			for _, secret := range []string{"private-key", "private-body", "private-req-id"} {
				if strings.Contains(msg, secret) {
					t.Fatalf("leaked %q in %q", secret, msg)
				}
			}
		})
	}
}

func TestAskOpenAIIncompleteResponse(t *testing.T) {
	calls := 0
	env := environment{
		getenv: func(string) string { return "private-key" },
		transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"private-partial"}]}]}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	out, errOut, err := execute(env, "", "ask", sample, "--provider", "openai", "--model", "example", "--send", "--yes")
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if err == nil {
		t.Fatal("expected error")
	}
	if out != "" || errOut != "" {
		t.Fatalf("unexpected output: stdout=%q stderr=%q", out, errOut)
	}
	msg := err.Error()
	if !strings.Contains(msg, "output token limit") {
		t.Fatalf("want output token limit hint in %q", msg)
	}
	for _, secret := range []string{"private-partial", "max_output_tokens", "private-key"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("leaked %q in %q", secret, msg)
		}
	}
}

func TestFlagErrors(t *testing.T) {
	for _, args := range [][]string{
		{"ask"}, {"ask", "not-found"}, {"ask", sample, "--yes"}, {"ask", sample, "--send"}, {"ask", sample, "--file", sample},
		{"ask", sample, "--provider", "openai"}, {"ask", "-", "--provider", "ollama", "--model", "model", "--send"},
		{"ask", sample, "--pod", "wrong/name"}, {"reproduce", sample, "--service", "incorrect"},
	} {
		if _, _, err := execute(environment{}, "", args...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestNamespaceFlag(t *testing.T) {
	noNS := `apiVersion: v1
kind: Service
metadata: {name: shop}
spec: {selector: {app: cart, tier: api}}
---
apiVersion: v1
kind: Pod
metadata: {name: cart-1, labels: {app: cart, tier: worker}}
`
	if _, _, err := execute(environment{}, noNS, "inspect", "-"); err == nil {
		t.Fatal("expected error without --namespace")
	}
	if out, _, err := execute(environment{}, noNS, "ask", "-", "-n", "lab"); err != nil || !strings.Contains(out, "in lab ") {
		t.Fatalf("ask stdin -n lab: err=%v out=%q", err, out)
	}
	if out, _, err := execute(environment{}, noNS, "inspect", "-", "--namespace", "lab"); err != nil || !strings.Contains(out, "zero_matches") {
		t.Fatalf("inspect stdin --namespace lab: err=%v out=%q", err, out)
	}
	file := filepath.Join(t.TempDir(), "no-ns.yaml")
	if err := os.WriteFile(file, []byte(noNS), 0600); err != nil {
		t.Fatal(err)
	}
	if out, _, err := execute(environment{}, "", "inspect", "--file", file, "-n", "lab"); err != nil || !strings.Contains(out, "zero_matches") {
		t.Fatalf("inspect file -n lab: err=%v out=%q", err, out)
	}
	if _, _, err := execute(environment{}, "", "inspect", "--live", "--namespace", "lab", "--service", "lab/shop"); err == nil || !strings.Contains(err.Error(), "--live") {
		t.Fatalf("expected --live rejection, got %v", err)
	}
	if _, _, err := execute(environment{}, noNS, "ask", "-", "--namespace", "BAD_NS"); err == nil {
		t.Fatal("expected invalid DNS label rejection")
	}
}
