package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/wonderg/kubemask/pkg/kubemask"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func httpReply(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(content)), Header: make(http.Header)}
}
func TestProviders(t *testing.T) {
	example := kubemask.Example{Mismatch: "fictional input", Control: "fictional control"}
	for _, tc := range []struct{ name, host, path, env, header, credential, reply string }{
		{"openai", "api.openai.com", "/v1/responses", "OPENAI_API_KEY", "Authorization", "Bearer test-key", `{"output":[{"type":"reasoning","content":[]},{"type":"message","content":[{"type":"output_text","text":"confirmed"}]}]}`},
		{"anthropic", "api.anthropic.com", "/v1/messages", "ANTHROPIC_API_KEY", "x-api-key", "test-key", `{"content":[{"type":"thinking","text":"omit"},{"type":"text","text":"confirmed"}]}`},
		{"gemini", "generativelanguage.googleapis.com", "/v1beta/models/model-1:generateContent", "GEMINI_API_KEY", "x-goog-api-key", "test-key", `{"candidates":[{"content":{"parts":[{"text":"omit","thought":true},{"text":"confirmed"}]}}]}`},
		{"deepseek", "api.deepseek.com", "/chat/completions", "DEEPSEEK_API_KEY", "Authorization", "Bearer test-key", `{"choices":[{"finish_reason":"stop","message":{"content":"confirmed","reasoning_content":"omit"}}]}`},
		{"ollama", "127.0.0.1:11434", "/api/chat", "", "", "", `{"message":{"content":"confirmed"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := Prepare(tc.name, "model-1", example)
			if err != nil {
				t.Fatal(err)
			}
			lookup := func(key string) string {
				if key != tc.env || tc.env == "" {
					t.Fatalf("unexpected key lookup %s", key)
				}
				return "test-key"
			}
			transport := roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != tc.host || req.URL.Path != tc.path || req.Method != "POST" || req.URL.RawQuery != "" {
					t.Fatalf("incorrect destination %v", req.URL)
				}
				if (tc.name == "ollama") != (req.URL.Scheme == "http") {
					t.Fatal("unexpected scheme")
				}
				if req.Header.Get(tc.header) != tc.credential {
					t.Fatal("wrong authentication")
				}
				if tc.name == "anthropic" && req.Header.Get("anthropic-version") == "" {
					t.Fatal("missing API version")
				}
				if _, ok := req.Context().Deadline(); !ok {
					t.Fatal("missing deadline")
				}
				data, err := io.ReadAll(req.Body)
				if err != nil || !json.Valid(data) || !strings.HasSuffix(request.Preview(), string(data)) {
					t.Fatal("body diverges from preview")
				}
				if !strings.Contains(string(data), "fictional input") || !strings.Contains(string(data), "fictional control") || strings.Contains(string(data), "test-key") {
					t.Fatal("bad body")
				}
				if tc.name == "openai" && !strings.Contains(string(data), `"store": false`) {
					t.Fatal("store should be false")
				}
				if tc.name == "deepseek" && (!strings.Contains(string(data), `"thinking"`) || !strings.Contains(string(data), `"disabled"`) || !strings.Contains(string(data), `"max_tokens": 2048`)) {
					t.Fatal("deepseek payload should disable thinking and cap max_tokens")
				}
				return httpReply(200, tc.reply), nil
			})
			got, err := request.Send(context.Background(), lookup, transport)
			if err != nil || got != "confirmed" {
				t.Fatalf("%q %v", got, err)
			}
		})
	}
}

func TestRefuseInvalidConfiguration(t *testing.T) {
	for _, model := range []string{"", "a/b", "bad?key", "x\ny", strings.Repeat("x", 130)} {
		if _, err := Prepare("gemini", model, kubemask.Example{}); err == nil {
			t.Fatal("invalid model accepted")
		}
	}
	for _, model := range []string{"", "model", "a/b"} {
		_, err := Prepare("unknown-provider-marker", model, kubemask.Example{})
		want := "unknown provider: use demo, codex, claude, openai, anthropic, gemini, deepseek or ollama"
		if err == nil || err.Error() != want {
			t.Fatalf("model %q: got %v, want %q", model, err, want)
		}
	}
	r, _ := Prepare("openai", "model", kubemask.Example{})
	_, err := r.Send(context.Background(), func(string) string { return "" }, roundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("request without key"); return nil, nil }))
	if err == nil {
		t.Fatal("expected missing key")
	}
}

func TestProviderErrorHandling(t *testing.T) {
	r, _ := Prepare("ollama", "demo", kubemask.Example{})
	for _, tc := range []struct {
		status int
		body   string
	}{
		{307, "private-marker"}, {401, "private-marker"}, {200, strings.Repeat("a", maxReply+1)},
		{200, `{"error":"private-marker"}`}, {200, "private-marker"}, {200, "{}"},
	} {
		calls := 0
		text, err := r.Send(context.Background(), nil, roundTrip(func(*http.Request) (*http.Response, error) {
			calls++
			res := httpReply(tc.status, tc.body)
			res.Header.Set("Location", "https://example.invalid/")
			return res, nil
		}))
		if err == nil || text != "" || calls != 1 || strings.Contains(err.Error(), "private-marker") {
			t.Fatalf("status %d: calls %d, err %v", tc.status, calls, err)
		}
	}
	text, err := parse("ollama", []byte(`{"message":{"content":"hey\u001b\r\u202e!"}}`))
	if err != nil || text != "hey!" {
		t.Fatal("terminal controls not removed")
	}
}

func TestProviderHTTPStatusHints(t *testing.T) {
	example := kubemask.Example{Mismatch: "fictional input", Control: "fictional control"}
	for _, p := range []struct{ name, env string }{
		{"openai", "OPENAI_API_KEY"},
		{"anthropic", "ANTHROPIC_API_KEY"},
		{"gemini", "GEMINI_API_KEY"},
		{"deepseek", "DEEPSEEK_API_KEY"},
		{"ollama", ""},
	} {
		t.Run(p.name, func(t *testing.T) {
			req, err := Prepare(p.name, "model-1", example)
			if err != nil {
				t.Fatal(err)
			}
			lookup := func(key string) string {
				if p.env == "" {
					t.Fatalf("unexpected credential lookup %s", key)
				}
				return "private-key"
			}
			authHint := p.env
			serverHint := "server error"
			if authHint == "" {
				authHint = "Ollama"
				serverHint = "Ollama"
			}
			for _, st := range []struct {
				code int
				want string
			}{
				{http.StatusBadRequest, "--model"},
				{http.StatusUnauthorized, authHint},
				{http.StatusForbidden, authHint},
				{http.StatusNotFound, "--model"},
				{http.StatusRequestTimeout, "--compact"},
				{http.StatusRequestEntityTooLarge, "--compact"},
				{http.StatusTooManyRequests, "rate limit"},
				{http.StatusInternalServerError, serverHint},
				{http.StatusServiceUnavailable, serverHint},
			} {
				calls := 0
				text, err := req.Send(context.Background(), lookup, roundTrip(func(*http.Request) (*http.Response, error) {
					calls++
					res := httpReply(st.code, "private-body")
					res.Header.Set("X-Request-Id", "private-req-id")
					return res, nil
				}))
				if err == nil || text != "" || calls != 1 {
					t.Fatalf("status %d: expected single error, got text=%q calls=%d err=%v", st.code, text, calls, err)
				}
				msg := err.Error()
				if !strings.Contains(msg, st.want) {
					t.Fatalf("status %d (%s): want %q in %q", st.code, p.name, st.want, msg)
				}
				for _, secret := range []string{"private-key", "private-body", "private-req-id"} {
					if strings.Contains(msg, secret) {
						t.Fatalf("status %d (%s): leaked %q in %q", st.code, p.name, secret, msg)
					}
				}
			}
			calls := 0
			_, err = req.Send(context.Background(), lookup, roundTrip(func(*http.Request) (*http.Response, error) {
				calls++
				res := httpReply(http.StatusTemporaryRedirect, "private-body")
				res.Header.Set("Location", "https://example.invalid/")
				res.Header.Set("X-Request-Id", "private-req-id")
				return res, nil
			}))
			if err == nil || calls != 1 || err.Error() != "provider returned HTTP 307" {
				t.Fatalf("redirect: got calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestOpenAIIncompleteResponse(t *testing.T) {
	req, err := Prepare("openai", "model-1", kubemask.Example{Mismatch: "fictional input", Control: "fictional control"})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(string) string { return "private-key" }

	for _, tc := range []struct {
		name     string
		body     string
		wantText string
		wantErr  string
	}{
		{
			name:    "partial text with max_output_tokens",
			body:    `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"message","content":[{"type":"output_text","text":"private-partial"}]}]}`,
			wantErr: "provider returned an incomplete response: output token limit reached",
		},
		{
			name:    "no text with max_output_tokens",
			body:    `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`,
			wantErr: "provider returned an incomplete response: output token limit reached",
		},
		{
			name:    "unknown reason",
			body:    `{"status":"incomplete","incomplete_details":{"reason":"private-reason"},"output":[{"type":"message","content":[{"type":"output_text","text":"private-partial"}]}]}`,
			wantErr: "provider returned an incomplete response",
		},
		{
			name:     "completed response",
			body:     `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"completed answer"}]}]}`,
			wantText: "completed answer",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			text, err := req.Send(context.Background(), lookup, roundTrip(func(*http.Request) (*http.Response, error) {
				calls++
				return httpReply(http.StatusOK, tc.body), nil
			}))
			if calls != 1 {
				t.Fatalf("calls = %d, want 1", calls)
			}
			if tc.wantErr != "" {
				if err == nil || text != "" || err.Error() != tc.wantErr {
					t.Fatalf("got text=%q err=%v, want err=%q", text, err, tc.wantErr)
				}
				return
			}
			if err != nil || text != tc.wantText {
				t.Fatalf("got text=%q err=%v, want text=%q", text, err, tc.wantText)
			}
		})
	}

	other, err := Prepare("ollama", "model-1", kubemask.Example{})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	text, err := other.Send(context.Background(), nil, roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return httpReply(http.StatusOK, `{"status":"incomplete","message":{"content":"ollama answer"}}`), nil
	}))
	if calls != 1 || err != nil || text != "ollama answer" {
		t.Fatalf("ollama: calls=%d text=%q err=%v", calls, text, err)
	}
}

func TestDeepSeekIncompleteAndReasoningOnly(t *testing.T) {
	req, err := Prepare("deepseek", "deepseek-flash", kubemask.Example{Mismatch: "fictional input", Control: "fictional control"})
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(string) string { return "private-key" }
	for _, tc := range []struct{ name, body, wantErr string }{
		{"length with partial content", `{"choices":[{"finish_reason":"length","message":{"content":"private-partial"}}]}`, "provider returned an incomplete response: output token limit reached"},
		{"length with empty content", `{"choices":[{"finish_reason":"length","message":{"content":""}}]}`, "provider returned an incomplete response: output token limit reached"},
		{"reasoning only", `{"choices":[{"finish_reason":"stop","message":{"content":"","reasoning_content":"private-reasoning"}}]}`, "provider returned no usable text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, err := req.Send(context.Background(), lookup, roundTrip(func(*http.Request) (*http.Response, error) {
				return httpReply(http.StatusOK, tc.body), nil
			}))
			if err == nil || text != "" || err.Error() != tc.wantErr {
				t.Fatalf("got text=%q err=%v, want err=%q", text, err, tc.wantErr)
			}
		})
	}
	if _, err := Prepare("deepseek", "", kubemask.Example{}); err == nil {
		t.Fatal("deepseek without --model accepted")
	}
}
