// Package provider constructs requests only from fictional examples.
// The CLI can preview the exact serialized body before credentials are read.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/wonderg/kubemask/pkg/kubemask"
)

const prompt = "Explain why this Kubernetes Service selects no Pod in the first YAML snapshot and what the control demonstrates. Refer to the exact resource names, label keys and values verbatim. Keep aliases intact. Do not invent identifiers, claim live connectivity, or propose shell commands. Answer briefly in plain text.\n\nVerified comparison:\n"
const maxReply = 1 << 20

// Model names also form a path component for Gemini. Disallow URL syntax.
var modelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

// Request holds no API key or reverse mapping.
type Request struct {
	cli                        *localCLI
	name, endpoint, credential string
	body                       []byte
}

// Preview returns the destination and request body without authentication headers.
func (r Request) Preview() string { return r.endpoint + "\n" + string(r.body) }

// Prepare builds a previewable request without reading credentials or starting a client.
func Prepare(name, model string, example kubemask.Example) (Request, error) {
	return fullPrompt(example).Prepare(name, model)
}

// Prepare wraps the exact previewed prompt for an API or CLI.
func (p Prompt) Prepare(name, model string) (Request, error) {
	var local bool
	switch name {
	case "codex", "claude":
		local = true
	case "openai", "anthropic", "gemini", "deepseek", "ollama":
	default:
		return Request{}, errors.New("unknown provider: use demo, codex, claude, openai, anthropic, gemini, deepseek or ollama")
	}
	if (!local || model != "") && !modelID.MatchString(model) {
		return Request{}, errors.New("supply a model ID with --model (letters, digits, dot, colon, dash or underscore)")
	}
	text := p.text
	if local {
		return cliRequest(name, model, text), nil
	}
	messages := []map[string]string{{"role": "user", "content": text}}
	var payload map[string]any
	r := Request{name: name}
	switch name {
	case "openai":
		r.endpoint = "https://api.openai.com/v1/responses"
		r.credential = "OPENAI_API_KEY"
		payload = map[string]any{"model": model, "store": false, "input": text, "max_output_tokens": 2048}
	case "anthropic":
		r.endpoint = "https://api.anthropic.com/v1/messages"
		r.credential = "ANTHROPIC_API_KEY"
		payload = map[string]any{"model": model, "max_tokens": 1024, "messages": messages}
	case "ollama":
		r.endpoint = "http://127.0.0.1:11434/api/chat"
		payload = map[string]any{"model": model, "stream": false, "messages": messages, "options": map[string]int{"num_predict": 1024}}
	case "deepseek":
		r.endpoint = "https://api.deepseek.com/chat/completions"
		r.credential = "DEEPSEEK_API_KEY"
		payload = map[string]any{"model": model, "messages": messages, "stream": false, "max_tokens": 2048, "thinking": map[string]string{"type": "disabled"}}
	case "gemini":
		r.endpoint = "https://generativelanguage.googleapis.com/v1beta/models/" + model + ":generateContent"
		r.credential = "GEMINI_API_KEY"
		payload = map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": text}}}}}
	}
	body, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return Request{}, errors.New("cannot encode provider request")
	}
	r.body = body
	return r, nil
}

// Send uses fixed destinations. Redirects could forward the body and
// custom provider credentials, so even same-host redirects are refused.
func (r Request) Send(ctx context.Context, getenv func(string) string, transport http.RoundTripper) (string, error) {
	return r.SendWithUsage(ctx, getenv, transport, nil)
}

// SendWithUsage also requests structured CLI output when counters are requested.
func (r Request) SendWithUsage(ctx context.Context, getenv func(string) string, transport http.RoundTripper, usage *Usage) (string, error) {
	if usage != nil {
		*usage = Usage{}
	}
	if r.cli != nil {
		if usage == nil {
			return r.cli.run(ctx, r.body)
		}
		raw, err := r.cli.metered().run(ctx, r.body)
		if err != nil {
			return "", err
		}
		return clientReply(r.name, raw, usage)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint, bytes.NewReader(r.body))
	if err != nil {
		return "", errors.New("cannot prepare provider request")
	}
	req.Header.Set("Content-Type", "application/json")
	if r.credential != "" {
		key := getenv(r.credential)
		if key == "" {
			return "", fmt.Errorf("set %s to use this provider", r.credential)
		}
		switch r.name {
		case "openai", "deepseek":
			req.Header.Set("Authorization", "Bearer "+key)
		case "anthropic":
			req.Header.Set("x-api-key", key)
			req.Header.Set("anthropic-version", "2023-06-01")
		case "gemini":
			req.Header.Set("x-goog-api-key", key)
		}
	}
	client := http.Client{
		Transport: transport, Timeout: 90 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", context.Canceled
		}
		return "", errors.New("provider request failed: check connectivity and provider availability")
	}
	// Report read errors below. Closing the response only releases transport resources.
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", statusError(r.name, r.credential, res.StatusCode)
	}
	buf, err := io.ReadAll(io.LimitReader(res.Body, maxReply+1))
	if err != nil || len(buf) > maxReply {
		return "", errors.New("invalid or oversized provider response")
	}
	if usage != nil {
		*usage = counters(r.name, buf)
	}
	return parse(r.name, buf)
}

type block struct {
	Type    string
	Text    string
	Thought bool
}

type reply struct {
	Status            string
	IncompleteDetails struct {
		Reason string
	} `json:"incomplete_details"`
	Output []struct {
		Type    string
		Content []block
	}
	Content    []block
	Candidates []struct{ Content struct{ Parts []block } }
	Message    struct{ Content string }
	Choices    []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct{ Content string }
	}
	Error json.RawMessage
}

func parse(name string, data []byte) (string, error) {
	var response reply
	if json.Unmarshal(data, &response) != nil || (len(response.Error) > 0 && string(response.Error) != "null") {
		return "", errors.New("invalid provider response")
	}
	var lines []string
	appendText := func(blocks []block, kind string) {
		for _, part := range blocks {
			if !part.Thought && part.Type == kind && part.Text != "" {
				lines = append(lines, part.Text)
			}
		}
	}
	switch name {
	case "openai":
		if response.Status == "incomplete" {
			return "", incompleteOpenAIError(response.IncompleteDetails.Reason)
		}
		for _, item := range response.Output {
			if item.Type == "message" {
				appendText(item.Content, "output_text")
			}
		}
	case "anthropic":
		appendText(response.Content, "text")
	case "ollama":
		lines = append(lines, response.Message.Content)
	case "deepseek":
		// Only message content is the answer. Any reasoning_content the
		// provider still returns is discarded, never shown or echoed.
		if len(response.Choices) > 0 {
			if response.Choices[0].FinishReason == "length" {
				return "", errors.New("provider returned an incomplete response: output token limit reached")
			}
			lines = append(lines, response.Choices[0].Message.Content)
		}
	case "gemini":
		if len(response.Candidates) > 0 {
			appendText(response.Candidates[0].Content.Parts, "")
		}
	}
	return cleanText(strings.Join(lines, "\n"))
}

func statusError(name, credential string, status int) error {
	var hint string
	switch {
	case status == http.StatusBadRequest:
		hint = "check --model and request settings"
	case status == http.StatusUnauthorized:
		if credential != "" {
			hint = "check " + credential
		} else {
			hint = "Ollama rejected authentication"
		}
	case status == http.StatusForbidden:
		if credential != "" {
			hint = "check " + credential + " permissions"
		} else {
			hint = "Ollama denied access"
		}
	case status == http.StatusNotFound:
		if name == "ollama" {
			hint = "check --model and Ollama"
		} else {
			hint = "check --model"
		}
	case status == http.StatusRequestTimeout:
		hint = "timed out, try again or use --compact"
	case status == http.StatusRequestEntityTooLarge:
		hint = "request too large, try --compact"
	case status == http.StatusTooManyRequests:
		hint = "rate limit exceeded, retry later"
	case status >= 500 && status <= 599:
		if name == "ollama" {
			hint = "check Ollama service"
		} else {
			hint = "provider server error, retry later"
		}
	}
	if hint == "" {
		return fmt.Errorf("provider returned HTTP %d", status)
	}
	return fmt.Errorf("provider returned HTTP %d: %s", status, hint)
}

func incompleteOpenAIError(reason string) error {
	if reason == "max_output_tokens" {
		return errors.New("provider returned an incomplete response: output token limit reached")
	}
	return errors.New("provider returned an incomplete response")
}

// ReadReply accepts bounded, untrusted browser text and strips terminal controls.
func ReadReply(r io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxReply+1))
	if err != nil || len(b) > maxReply {
		return "", errors.New("cannot read chat reply within 1 MiB")
	}
	text, err := cleanText(string(b))
	if strings.HasPrefix(text, prompt) || strings.HasPrefix(text, compactIntro) {
		return "", errors.New("expected the chat reply, received a prompt")
	}
	return text, err
}

// Model responses are untrusted text, even on a local terminal.
func cleanText(input string) (string, error) {
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			return r
		}
		return -1
	}, input))
	if text == "" {
		return "", errors.New("provider returned no usable text")
	}
	return text, nil
}
