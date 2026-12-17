package provider

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wonderg/kubemask/pkg/kubemask"
)

func TestVerifiedPrompts(t *testing.T) {
	b, err := os.ReadFile("../../examples/input.yaml")
	if err != nil {
		t.Fatal(err)
	}
	x, err := kubemask.Reproduce(strings.NewReader(string(b)), kubemask.Options{})
	if err != nil {
		t.Fatal(err)
	}
	full, err := BuildPrompt(x, false)
	if err != nil || !strings.Contains(full.Text(), x.Mismatch) || !strings.Contains(full.Text(), x.Control) {
		t.Fatal(err)
	}
	short, err := BuildPrompt(x, true)
	if err != nil || Estimate(short.Text()) >= Estimate(full.Text()) || len(short.Text()) >= len(full.Text()) || !strings.Contains(short.Stats(), "saved") {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "claude"} {
		req, err := short.Prepare(name, "")
		if err != nil || string(req.body) != short.Text() {
			t.Fatal(err)
		}
	}
	x.Control = x.Mismatch
	if _, err := BuildPrompt(x, true); err == nil {
		t.Fatal("corrupt control accepted")
	}
}

func TestCounterPrivacy(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"openai", `{"usage":{"input_tokens":0,"output_tokens":5,"total_tokens":5}}`, "input=0 output=5 total=5"},
		{"openai", `{"usage":{"input_tokens":24,"input_tokens_details":{"cached_tokens":8},"output_tokens":10,"output_tokens_details":{"reasoning_tokens":3},"total_tokens":34}}`, "input=24 output=10 total=34 cached=8 thoughts=3"},
		{"openai", `{"usage":{"input_tokens":24,"input_tokens_details":{"cached_tokens":0},"output_tokens":10,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":34}}`, "input=24 output=10 total=34 cached=0 thoughts=0"},
		{"openai", `{"usage":{"input_tokens":24,"output_tokens":10,"total_tokens":34}}`, "input=24 output=10 total=34"},
		{"openai", `{"usage":null}`, "unavailable"},
		{"openai", `{"usage":{"input_tokens":24,"input_tokens_details":{"cached_tokens":"private-marker"}}}`, "unavailable"},
		{"anthropic", `{"usage":{"input_tokens":10,"output_tokens":3,"cache_read_input_tokens":9,"cache_creation_input_tokens":2}}`, "input=10 output=3 cache_read=9 cache_creation=2"},
		{"gemini", `{"usageMetadata":{"promptTokenCount":19,"candidatesTokenCount":11,"totalTokenCount":34,"thoughtsTokenCount":4}}`, "input=19 output=11 total=34 thoughts=4"},
		{"ollama", `{"prompt_eval_count":17,"eval_count":2}`, "input=17 output=2"},
		{"openai", `{"usage":{"input_tokens":"private-marker"}}`, "unavailable"},
		{"openai", `{"usage":{"input_tokens":-1}}`, "unavailable"},
		{"gemini", "{}", "unavailable"},
	} {
		if got := counters(tc.name, []byte(tc.data)).String(); got != tc.want {
			t.Fatal(tc.name, got)
		}
	}
}

func TestMeteredClientErrors(t *testing.T) {
	for _, tc := range []struct{ name, reply string }{
		{"codex", `{"type":"item.completed","item":{"type":"agent_message","text":"private-marker"}}`},
		{"codex", `{"type":"error","message":"private-marker"}`},
		{"codex", "private-marker"},
		{"claude", `{"type":"result","is_error":true,"result":"private-marker"}`},
		{"claude", `{"type":"unexpected","result":"private-marker"}`},
	} {
		out, err := clientReply(tc.name, tc.reply, &Usage{})
		if err == nil || out != "" || strings.Contains(err.Error(), "private") {
			t.Fatal(out, err)
		}
	}
}

func TestEstimateBoundaries(t *testing.T) {
	for s, want := range map[string]int{"": 0, " ": 0, "  ": 1, "        ": 1, "         ": 1, "          ": 2, "abcde": 2, "1234": 2, "ab-1234": 4, "a\nb": 3, "é漢": 2, "!?": 2} {
		if got := Estimate(s); got != want {
			t.Errorf("%q estimated %d, want %d", s, got, want)
		}
	}
}

func TestManualReplyBoundary(t *testing.T) {
	for _, s := range []string{"", prompt + "x", compactIntro + "x", strings.Repeat("x", maxReply+1), "\x00\x1b\u202e"} {
		if got, err := ReadReply(strings.NewReader(s)); err == nil || got != "" {
			t.Fatal("bad reply accepted")
		}
	}
	s := strings.Repeat("x", maxReply)
	if got, err := ReadReply(strings.NewReader(s)); err != nil || got != s {
		t.Fatal("exact limit rejected")
	}
	if got, err := ReadReply(strings.NewReader(" \x1bword\n\u202eok ")); err != nil || got != "word\nok" {
		t.Fatal(got, err)
	}
}

func TestMeteredRequests(t *testing.T) {
	r, err := Prepare("ollama", "model", kubemask.Example{})
	if err != nil {
		t.Fatal(err)
	}
	var u Usage
	for _, tc := range []struct{ body, want string }{
		{`{"message":{"content":"OK"},"prompt_eval_count":10,"eval_count":0}`, "input=10 output=0"},
		{`{"message":{"content":"OK"}}`, "unavailable"},
	} {
		got, err := r.SendWithUsage(t.Context(), nil, roundTrip(func(*http.Request) (*http.Response, error) { return httpReply(200, tc.body), nil }), &u)
		if err != nil || got != "OK" || u.String() != tc.want {
			t.Fatal(got, u, err)
		}
	}
	for _, tc := range []struct{ name, reply, want string }{
		{"claude", `{"type":"result","result":"OK","usage":{"input_tokens":2,"output_tokens":0,"cache_creation_input_tokens":9},"session_id":"private"}`, "input=2 output=0 cache_creation=9"},
		{"codex", `{"type":"thread.started","thread_id":"private"}

{"type":"item.completed","item":{"type":"agent_message","text":"old"}}
{"type":"item.completed","item":{"type":"agent_message","text":"OK"}}
{"type":"turn.completed","usage":{"input_tokens":4,"output_tokens":1,"cached_input_tokens":2}}`, "input=4 output=1 cached=2"},
	} {
		dir := t.TempDir()
		t.Setenv("PATH", dir)
		r, err := Prepare(tc.name, "model", kubemask.Example{})
		if err != nil {
			t.Fatal(err)
		}
		before := slices.Clone(r.cli.args)
		metered := r.cli.metered()
		if tc.name == "codex" {
			if metered.args[1] != "--json" {
				t.Fatal(metered.args)
			}
			metered.args = slices.Delete(metered.args, 1, 2)
		} else {
			idx := slices.Index(metered.args, "--output-format")
			if idx < 0 || metered.args[idx+1] != "json" {
				t.Fatal(metered.args)
			}
			metered.args[idx+1] = "text"
		}
		if !slices.Equal(before, metered.args) {
			t.Fatal("changed client restrictions")
		}
		if got, err := r.SendWithUsage(t.Context(), nil, nil, &u); err == nil || got != "" || u.String() != "unavailable" {
			t.Fatal("missing client or stale counters")
		}
		stub := "#!/bin/sh\n/bin/cat >/dev/null\n/bin/cat <<'MESSAGE'\n" + tc.reply + "\nMESSAGE\n"
		if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
		got, err := r.SendWithUsage(t.Context(), nil, nil, &u)
		if err != nil || got != "OK" || u.String() != tc.want || !slices.Equal(before, r.cli.args) {
			t.Fatal(got, u, err)
		}
	}
}
