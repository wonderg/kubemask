package cli

import (
	"strings"
	"testing"
)

func TestPodFlagHelp(t *testing.T) {
	for _, name := range []string{"inspect", "ask", "chat", "decode", "reproduce"} {
		out, _, err := execute(environment{}, "", name, "--help")
		if err != nil || !strings.Contains(out, "--file") || !strings.Contains(out, "--service") {
			t.Fatalf("%s help missing shared input flags: %v", name, err)
		}
		if strings.Contains(out, "--pod string") != (name != "inspect") {
			t.Errorf("unexpected --pod visibility in %s help", name)
		}
	}
	for _, args := range [][]string{
		{"inspect", sample, "--pod", "lab/example"},
		{"--pod", "lab/example", "inspect", sample},
	} {
		out, _, err := execute(environment{}, "", args...)
		if out != "" || err == nil || err.Error() != "inspect compares all supplied Pods, omit --pod" {
			t.Errorf("unexpected result for %q: %v", args, err)
		}
	}
}

func TestPromptFlagHelp(t *testing.T) {
	ask, _, err := execute(environment{}, "", "ask", "--help")
	if err != nil {
		t.Fatal(err)
	}
	intro, _, _ := strings.Cut(ask, "Usage:")
	for _, text := range []string{
		"non-demo --provider", "--compact", "--usage", "--model", "--send",
		"nonzero --max-input-tokens", "0 disables", "previews provider requests by default",
	} {
		if !strings.Contains(intro, text) {
			t.Errorf("ask help introduction missing %q", text)
		}
	}
	if !strings.Contains(ask, "with --send, skip interactive confirmation") {
		t.Error("ask help missing --yes dependency on --send")
	}

	chat, _, err := execute(environment{}, "", "chat", "--help")
	if err != nil || strings.Contains(chat, "--provider") {
		t.Fatal("chat help should be independent of providers", err)
	}
	for _, flag := range []string{"--compact", "--usage", "--max-input-tokens"} {
		if !strings.Contains(chat, flag) {
			t.Errorf("chat help missing %s", flag)
		}
	}
	if !strings.Contains(chat, "saving it enables later decoding with decode --session") {
		t.Error("chat help should explain that saving --session enables later decoding")
	}
	if strings.Contains(chat, "required private local session") {
		t.Error("chat help should keep --session optional")
	}

	decode, _, err := execute(environment{}, "", "decode", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(decode, "required private local session file created by chat --session") {
		t.Error("decode help should mark --session as required")
	}
}

func TestShellCompletions(t *testing.T) {
	for shell, marker := range map[string]string{
		"bash":       "# bash completion",
		"zsh":        "#compdef kubemask",
		"fish":       "complete -c kubemask",
		"powershell": "Register-ArgumentCompleter",
	} {
		out, _, err := execute(environment{}, "", "completion", shell)
		if err != nil {
			t.Fatalf("completion %s: %v", shell, err)
		}
		if !strings.Contains(out, marker) || !strings.Contains(out, "kubemask") {
			t.Errorf("completion %s script missing %q", shell, marker)
		}
	}
}
