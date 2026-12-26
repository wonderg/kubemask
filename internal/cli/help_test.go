package cli

import (
	"strings"
	"testing"
)

func TestRootHelpPrivacy(t *testing.T) {
	out, _, err := execute(environment{}, "", "--help")
	if err != nil {
		t.Fatal(err)
	}
	intro, _, _ := strings.Cut(out, "Usage:")
	if !strings.HasPrefix(intro, "KubeMask is your privacy layer between AI assistants and Kubernetes.") {
		t.Error("root help should introduce KubeMask's privacy purpose first")
	}
	for _, want := range []string{"offline by default", "inspect --live", "ask --send"} {
		if !strings.Contains(intro, want) {
			t.Errorf("root help introduction missing %q", want)
		}
	}
}

func TestOfflineHelpExamples(t *testing.T) {
	const setup = "dir=$(mktemp -d)"
	const chat = `kubemask chat examples/input.yaml --session "$dir/case.key" --out "$dir/prompt.txt"`
	for name, want := range map[string][]string{
		"ask":  {"kubemask ask examples/input.yaml"},
		"chat": {setup, chat},
		"decode": {
			setup, chat,
			`grep '^Service ' "$dir/prompt.txt" > "$dir/reply.txt"`,
			`kubemask decode examples/input.yaml --session "$dir/case.key" --reply "$dir/reply.txt"`,
		},
		"inspect":   {"kubemask inspect examples/input.yaml"},
		"reproduce": {"kubemask reproduce examples/input.yaml"},
	} {
		out, _, err := execute(environment{}, "", name, "--help")
		if err != nil {
			t.Fatal(err)
		}
		_, after, _ := strings.Cut(out, "Examples:\n")
		examples, _, _ := strings.Cut(after, "\n\n")
		for _, line := range want {
			if !strings.Contains(examples, line) {
				t.Errorf("%s help missing example %q", name, line)
			}
		}
		if strings.Contains(examples, "--send") || strings.Contains(examples, "--live") {
			t.Errorf("%s examples must stay offline", name)
		}
	}
}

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
	if !strings.Contains(chat, "same manifest bytes") || !strings.Contains(chat, "private file") {
		t.Error("chat help should explain what to keep when reading stdin with --session")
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

func TestFlagCompletions(t *testing.T) {
	// Cobra ends stdout with :4 to disable file completion or :0 to allow it.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"ask", "--provider", ""}, "demo\ncodex\nclaude\nopenai\nanthropic\ngemini\ndeepseek\nollama\n:4\n"},
		{[]string{"ask", "--provider", "de"}, "demo\ndeepseek\n:4\n"},
		{[]string{"ask", "--provider", "other"}, ":4\n"},
		{[]string{"inspect", "--output", ""}, "text\njson\n:4\n"},
		{[]string{"inspect", "--output", "te"}, "text\n:4\n"},
		{[]string{"inspect", "-o", "j"}, "json\n:4\n"},
		{[]string{"ask", "examples/"}, ":0\n"},
		{[]string{"inspect", "-f", "examples/"}, ":0\n"},
		{[]string{"reproduce", "-o", "examples/"}, ":0\n"},
	} {
		out, _, err := execute(environment{}, "", append([]string{"__complete"}, tc.args...)...)
		if err != nil || out != tc.want {
			t.Errorf("__complete %q returned %q, %v, want %q", tc.args, out, err, tc.want)
		}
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
