package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wonderg/kubemask/internal/provider"
	"github.com/wonderg/kubemask/pkg/kubemask"
)

func TestManualChat(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	env := environment{getenv: func(string) string { t.Fatal("credential lookup"); return "" }, transport: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("network"); return nil, nil })}
	prompt, stats, err := execute(env, "", "chat", sample, "--usage")
	if err != nil || !strings.Contains(prompt, "kind: Service") || !strings.Contains(stats, "estimated") || strings.Contains(prompt, "estimated") {
		t.Fatal(err, prompt, stats)
	}
	checkPrivate(t, prompt+stats)
	session := filepath.Join(dir, "local.key")
	file := filepath.Join(dir, "prompt.txt")
	out, stats, err := execute(env, "", "chat", sample, "--compact", "--usage", "--out", file, "--session", session)
	if err != nil || out != "" || !strings.Contains(stats, "saved") {
		t.Fatal(err, out, stats)
	}
	for _, path := range []string{session, file} {
		f, err := os.Stat(path)
		if err != nil || f.Mode().Perm() != 0600 {
			t.Fatal(err, f)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checkPrivate(t, string(b))
	}
	b, _ := os.ReadFile(file)
	if len(b) >= len(prompt) || strings.Contains(string(b), "estimated") {
		t.Fatal(string(b))
	}
	if _, _, err := execute(env, "", "chat", sample, "--out", file); err == nil {
		t.Fatal("overwritten prompt")
	}
	if _, _, err := execute(env, "", "chat", sample, "--session", session); err == nil {
		t.Fatal("overwritten session")
	}
	alias := regexp.MustCompile("service-[a-f0-9]+").FindString(string(b))
	reply := "\x1b" + alias + "! " + alias + "-extra\u202e"
	out, diag, err := execute(env, reply, "decode", sample, "--session", session)
	if err != nil || diag != "" || out != "payments-api! "+alias+"-extra\n" {
		t.Fatal(err, out, diag)
	}
	answer := filepath.Join(dir, "answer")
	if err := os.WriteFile(answer, []byte(reply), 0600); err != nil {
		t.Fatal(err)
	}
	out, _, err = execute(env, "", "decode", sample, "--session", session, "--reply", answer)
	if err != nil || !strings.Contains(out, "payments-api!") {
		t.Fatal(err, out)
	}
	for _, args := range [][]string{{"decode", "../../examples/list.yaml", "--session", session}, {"decode", sample, "--session", file}, {"decode", sample, "--session", session, "--include-missing"}, {"decode", sample, "--session", session, "--reply", file}, {"chat", sample, "--send"}, {"decode", "-", "--session", session}} {
		if out, _, err := execute(env, reply, args...); err == nil || out != "" {
			t.Fatal(args, err, out)
		}
	}
	if out, _, err := execute(env, strings.Repeat("x", 1<<20+1), "decode", sample, "--session", session); err == nil || out != "" {
		t.Fatal("oversized reply accepted")
	}
}

func TestChatSessionStdinNote(t *testing.T) {
	manifest, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		input       []string
		withSession bool
		wantNote    bool
	}{
		{"stdin with session", []string{"-"}, true, true},
		{"file flag with stdin and session", []string{"--file", "-"}, true, true},
		{"stdin without session", []string{"-"}, false, false},
		{"file with session", []string{sample}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"chat"}, tc.input...)
			if tc.withSession {
				args = append(args, "--session", filepath.Join(t.TempDir(), "local.key"))
			}
			out, stderr, err := execute(environment{}, string(manifest), args...)
			if err != nil || !strings.Contains(out, "kind: Service") || strings.Contains(out, "same manifest bytes") {
				t.Fatalf("expected the fictional prompt on stdout without a session note: %v", err)
			}
			if tc.wantNote {
				if !strings.Contains(stderr, "same manifest bytes") || !strings.Contains(stderr, "private file") {
					t.Errorf("stderr should explain how to keep the manifest for decode, got %q", stderr)
				}
			} else if stderr != "" {
				t.Errorf("unexpected stderr: %q", stderr)
			}
		})
	}
}

func TestPromptBudget(t *testing.T) {
	env := environment{getenv: func(string) string { t.Fatal("credentials"); return "" }, transport: roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("network"); return nil, nil })}
	for _, name := range []string{"claude", "codex", "openai", "anthropic", "gemini", "ollama"} {
		args := []string{"ask", sample, "--provider", name, "--model", "example", "--usage", "--compact"}
		out, stats, err := execute(env, "", args...)
		if err != nil || !strings.Contains(stats, "saved") || !strings.Contains(out, "service-") || strings.Contains(out, "kind: Service") {
			t.Fatal(name, err, out, stats)
		}
		checkPrivate(t, out+stats)
		out, _, err = execute(env, "", append(args, "--send", "--yes", "--max-input-tokens", "1")...)
		if err == nil || out != "" || !strings.Contains(err.Error(), "budget") {
			t.Fatal(name, err, out)
		}
	}
	if out, _, err := execute(env, "", "chat", sample, "--max-input-tokens", "1"); err == nil || out != "" {
		t.Fatal("budget not enforced")
	}
}

func TestReportedUsage(t *testing.T) {
	for _, tc := range []struct{ name, reply, want string }{
		{"openai", `{"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":11,"output_tokens":5,"total_tokens":16}}`, "input=11 output=5 total=16"},
		{"anthropic", `{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":11,"output_tokens":5,"cache_read_input_tokens":4,"cache_creation_input_tokens":2}}`, "input=11 output=5 cache_read=4 cache_creation=2"},
		{"gemini", `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5,"totalTokenCount":19,"thoughtsTokenCount":3}}`, "input=11 output=5 total=19 thoughts=3"},
		{"ollama", `{"message":{"content":"ok"},"prompt_eval_count":11,"eval_count":0}`, "input=11 output=0"},
		{"ollama", `{"message":{"content":"ok"}}`, "unavailable"},
	} {
		env := environment{getenv: func(string) string { return "test-secret" }, transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			checkPrivate(t, string(b))
			if strings.Contains(string(b), "kind: Service") || !strings.Contains(string(b), "service-") {
				t.Fatal("wrong payload")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.reply))}, nil
		})}
		out, stats, err := execute(env, "", "ask", sample, "--masked", "--send", "--yes", "--provider", tc.name, "--model", "example", "--compact", "--usage")
		if err != nil || !strings.Contains(stats, tc.want) || !strings.Contains(out, "ok") {
			t.Fatal(fmt.Sprint(tc.name, err, out, stats))
		}
		checkPrivate(t, stats+out)
	}
}

func TestCLIUsage(t *testing.T) {
	for _, name := range []string{"claude", "codex"} {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		stub := `#!/bin/sh
/bin/cat >/dev/null
case "$*" in
 *--json*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"confirmed"}}'
 echo '{"type":"turn.completed","usage":{"input_tokens":84,"output_tokens":5,"cached_input_tokens":3}}';;
 *"--output-format json"*) echo '{"type":"result","is_error":false,"result":"confirmed","usage":{"input_tokens":84,"output_tokens":5},"session_id":"private-info"}';;
 *) exit 5;;
esac`
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
		out, stats, err := execute(environment{}, "", "ask", sample, "--provider", name, "--send", "--yes", "--usage", "--compact", "--masked")
		if err != nil || !strings.Contains(stats, "input=84 output=5") || !strings.Contains(out, "confirmed") || strings.Contains(out+stats, "private-info") {
			t.Fatal(name, err, stats, out)
		}
	}
}

func TestManualChatControls(t *testing.T) {
	d := t.TempDir()
	key := filepath.Join(d, "session")
	src := "../../examples/list.yaml"
	flags := []string{"--include-missing", "--pod", "lab/batch"}
	out, _, err := execute(environment{}, "", append([]string{"chat", src, "--compact", "--session", key}, flags...)...)
	if err != nil || !strings.Contains(out, "null") {
		t.Fatal(err, out)
	}
	id := regexp.MustCompile("pod-[a-f0-9]+").FindString(out)
	args := append([]string{"decode", src, "--session", key}, flags...)
	if v, _, err := execute(environment{}, id, args...); err != nil || v != "batch\n" {
		t.Fatal(v, err)
	}
	for _, bad := range []string{"", "a foreign alias pod-abcdef", "\x1b", out} {
		if v, _, err := execute(environment{}, bad, args...); err == nil || v != "" {
			t.Fatal("invalid reply accepted")
		}
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	if v, _, err := execute(environment{}, id, args...); err == nil || v != "" {
		t.Fatal("insecure key accepted")
	}
	for _, args := range [][]string{{"chat", sample, "--max-input-tokens", "-1"}, {"chat", sample, "--session", "-"}, {"ask", sample, "--compact"}, {"chat", sample, "--out", key, "--session", key}, {"decode", sample}, {"chat", sample, "--max-changes", "0"}} {
		if v, _, err := execute(environment{}, "", args...); err == nil || v != "" {
			t.Fatal(args)
		}
	}
}

func TestManualReplyUsage(t *testing.T) {
	key := filepath.Join(t.TempDir(), "session")
	p, _, err := execute(environment{}, "", "chat", sample, "--session", key)
	if err != nil {
		t.Fatal(err)
	}
	id := regexp.MustCompile("service-[a-f0-9]+").FindString(p)
	out, stats, err := execute(environment{}, id, "decode", sample, "--session", key, "--usage")
	if err != nil || out != "payments-api\n" || !strings.Contains(stats, "estimated output=") || strings.Contains(stats, id) {
		t.Fatal(err, out, stats)
	}
	checkPrivate(t, stats)
}

func TestChatFileErrors(t *testing.T) {
	dir := t.TempDir()
	key, missing, link := filepath.Join(dir, "key"), filepath.Join(dir, "absent"), filepath.Join(dir, "link")
	p, _, err := execute(environment{}, "", "chat", sample, "--session", key, "--out", "-")
	if err != nil || !strings.Contains(p, "kind: Service") {
		t.Fatal(err)
	}
	if err := os.Symlink(key, link); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"chat"}, {"chat", sample, "-f", sample}, {"chat", missing}, {"chat", "-"},
		{"chat", sample, "--out", link}, {"chat", sample, "--session", link},
		{"chat", sample, "--out", missing, "--session", missing},
		{"decode", sample, "--session", key, "--reply", key}, {"decode", sample, "--session", key, "--reply", missing},
		{"decode", sample, "--session", link}, {"decode", sample, "--session", dir},
	} {
		if out, stats, err := execute(environment{}, "invalid", args...); err == nil || out+stats != "" || strings.Contains(err.Error(), dir) {
			t.Fatalf("%v: %q, %q, %v", args, out, stats, err)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("created output for failed export")
	}
	if err := os.Chmod(key, 0000); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if out, _, err := execute(environment{}, "", "decode", sample, "--session", key); err == nil || out != "" || !strings.Contains(err.Error(), "owner-only") {
			t.Fatal("unreadable session accepted", err)
		}
	}
}

type failingDiagnostics struct{ after int }

func (w *failingDiagnostics) Write(b []byte) (int, error) {
	if w.after == 0 {
		return 0, io.ErrClosedPipe
	}
	w.after--
	return len(b), nil
}

func TestFailedUsageOutput(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	p, _, err := execute(environment{}, "", "chat", sample, "--session", key)
	if err != nil {
		t.Fatal(err)
	}
	alias := regexp.MustCompile("service-[a-f0-9]+").FindString(p)
	for _, tc := range []struct {
		args    []string
		allowed int
	}{
		{[]string{"chat", sample, "--usage"}, 0},
		{[]string{"decode", sample, "--session", key, "--usage"}, 0},
		{[]string{"ask", sample, "--provider", "ollama", "--model", "example", "--usage", "--send", "--yes"}, 0},
		{[]string{"ask", sample, "--provider", "ollama", "--model", "example", "--usage", "--send", "--yes"}, 1},
	} {
		calls := 0
		c := newCommand(environment{transport: roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"message":{"content":"OK"},"eval_count":2}`))}, nil
		})})
		c.SetArgs(tc.args)
		c.SetIn(strings.NewReader(alias))
		c.SetErr(&failingDiagnostics{after: tc.allowed})
		var out strings.Builder
		c.SetOut(&out)
		if err := c.Execute(); !errors.Is(err, io.ErrClosedPipe) || out.Len() != 0 || calls != tc.allowed {
			t.Fatal(tc.args, err, out.String(), calls)
		}
	}
}

func TestBudgetExactThreshold(t *testing.T) {
	c := New()
	if p, err := (promptOptions{compact: true}).build(c, kubemask.Example{}); err == nil || p.Text() != "" {
		t.Fatal("invalid compact example accepted")
	}
	data, err := os.Open(sample)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = data.Close() }()
	x, err := kubemask.Reproduce(data, kubemask.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, short := range []bool{false, true} {
		opts := promptOptions{compact: short}
		p, err := opts.build(c, x)
		if err != nil {
			t.Fatal(err)
		}
		opts.budget = provider.Estimate(p.Text())
		if exact, err := opts.build(c, x); err != nil || exact.Text() != p.Text() {
			t.Fatal("exact budget rejected or truncated", err)
		}
		opts.budget--
		if over, err := opts.build(c, x); err == nil || over.Text() != "" {
			t.Fatal("over budget accepted")
		}
	}
}

func TestOverBudgetHintMatchesCompact(t *testing.T) {
	for _, args := range [][]string{
		{"chat", sample, "--compact", "--usage", "--max-input-tokens", "1"},
		{"ask", sample, "--provider", "openai", "--model", "example", "--compact", "--usage", "--max-input-tokens", "1"},
	} {
		out, stats, err := execute(environment{}, "", args...)
		if err == nil || out != "" || !strings.Contains(err.Error(), "compact prompt exceeds") ||
			!strings.Contains(err.Error(), "--max-input-tokens") || strings.Contains(err.Error(), "try --compact") {
			t.Fatal(args, out, err)
		}
		if !strings.Contains(stats, "estimated") {
			t.Fatal(args, "usage estimate missing from stderr", stats)
		}
	}
	for _, args := range [][]string{
		{"chat", sample, "--max-input-tokens", "1"},
		{"ask", sample, "--provider", "openai", "--model", "example", "--max-input-tokens", "1"},
	} {
		out, _, err := execute(environment{}, "", args...)
		if err == nil || out != "" || !strings.Contains(err.Error(), "try --compact") {
			t.Fatal(args, out, err)
		}
	}
}

func TestPrivateIOFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	ro, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAndClose(ro, []byte("new")); err == nil || strings.Contains(err.Error(), path) {
		t.Fatal("write error leaked or ignored", err)
	}
	wo, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := readAndClose(wo); err == nil || len(data) != 0 || strings.Contains(err.Error(), path) {
		t.Fatal("read error leaked or ignored", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatal("changed session")
	}
}

func TestChatOutputDirectoryChecks(t *testing.T) {
	dir := t.TempDir()
	session := filepath.Join(dir, "case.key")
	missingDir := filepath.Join(dir, "missing")
	missingOut := filepath.Join(missingDir, "prompt.txt")
	regularParent := filepath.Join(dir, "regular")
	if err := os.WriteFile(regularParent, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	fileParentOut := filepath.Join(regularParent, "prompt.txt")

	for _, outPath := range []string{missingOut, fileParentOut} {
		out, errOut, err := execute(environment{}, "", "chat", sample, "--session", session, "--out", outPath)
		if err == nil || out != "" || errOut != "" {
			t.Fatalf("%s: got out=%q errOut=%q err=%v", outPath, out, errOut, err)
		}
		if strings.Contains(err.Error(), dir) {
			t.Fatalf("leaked path in %q", err.Error())
		}
		if _, err := os.Lstat(session); !os.IsNotExist(err) {
			t.Fatalf("created session on failure for %s", outPath)
		}
	}
	if _, err := os.Lstat(missingDir); !os.IsNotExist(err) {
		t.Fatal("created missing directory")
	}
	if got, err := os.ReadFile(regularParent); err != nil || string(got) != "original" {
		t.Fatal("modified regular parent")
	}

	if err := os.Mkdir(missingDir, 0700); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := execute(environment{}, "", "chat", sample, "--session", session, "--out", missingOut)
	if err != nil || out != "" || errOut != "" {
		t.Fatalf("retry failed: out=%q errOut=%q err=%v", out, errOut, err)
	}
	for _, path := range []string{session, missingOut} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("missing output %s: %v", path, err)
		}
	}

	stdoutSession := filepath.Join(dir, "stdout.key")
	out, errOut, err = execute(environment{}, "", "chat", sample, "--session", stdoutSession, "--out", "-")
	if err != nil || errOut != "" || !strings.Contains(out, "kind: Service") {
		t.Fatalf("stdout --out -: out=%q errOut=%q err=%v", out, errOut, err)
	}
}
