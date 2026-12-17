package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Usage includes only counters explicitly reported by a provider. Preserve
// missing values and never add overlapping categories into a synthetic total.
type Usage struct {
	Input      *int64 `json:"input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Total      *int64 `json:"total_tokens"`
	Cached     *int64 `json:"cached_input_tokens"`
	CacheRead  *int64 `json:"cache_read_input_tokens"`
	CacheWrite *int64 `json:"cache_creation_input_tokens"`
	Thoughts   *int64 `json:"reasoning_output_tokens"`
}

func (u Usage) String() string {
	var values []string
	for _, field := range []struct {
		name string
		n    *int64
	}{
		{"input", u.Input}, {"output", u.Output}, {"total", u.Total}, {"cached", u.Cached}, {"cache_read", u.CacheRead}, {"cache_creation", u.CacheWrite}, {"thoughts", u.Thoughts},
	} {
		if field.n != nil && *field.n >= 0 {
			values = append(values, fmt.Sprintf("%s=%d", field.name, *field.n))
		}
	}
	if len(values) == 0 {
		return "unavailable"
	}
	return strings.Join(values, " ")
}

func counters(name string, data []byte) Usage {
	var r struct {
		Usage struct {
			Usage
			InputDetails *struct {
				Cached *int64 `json:"cached_tokens"`
			} `json:"input_tokens_details"`
			OutputDetails *struct {
				Reasoning *int64 `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		}
		UsageMetadata struct{ PromptTokenCount, CandidatesTokenCount, TotalTokenCount, ThoughtsTokenCount, CachedContentTokenCount *int64 }
		Prompt        *int64 `json:"prompt_eval_count"`
		Eval          *int64 `json:"eval_count"`
	}
	if json.Unmarshal(data, &r) != nil {
		return Usage{}
	}
	switch name {
	case "ollama":
		return Usage{Input: r.Prompt, Output: r.Eval}
	case "gemini":
		v := r.UsageMetadata
		return Usage{Input: v.PromptTokenCount, Output: v.CandidatesTokenCount, Total: v.TotalTokenCount, Thoughts: v.ThoughtsTokenCount, Cached: v.CachedContentTokenCount}
	default:
		u := r.Usage.Usage
		// The OpenAI Responses API nests cache and reasoning counts in
		// detail objects instead of the flat fields other parsers use.
		// They are already included in the reported total, so only fill
		// the missing counters and never adjust the total.
		if name == "openai" {
			if u.Cached == nil && r.Usage.InputDetails != nil {
				u.Cached = r.Usage.InputDetails.Cached
			}
			if u.Thoughts == nil && r.Usage.OutputDetails != nil {
				u.Thoughts = r.Usage.OutputDetails.Reasoning
			}
		}
		return u
	}
}

func (c localCLI) metered() localCLI {
	c.args = slices.Clone(c.args)
	if c.program == "codex" {
		c.args = slices.Insert(c.args, 1, "--json")
	} else {
		i := slices.Index(c.args, "--output-format")
		c.args[i+1] = "json"
	}
	return c
}

// Parse only the final answer and numeric counters. Raw client events may
// include tool output, account information or session IDs.
func clientReply(name, raw string, u *Usage) (string, error) {
	invalid := errors.New("invalid metered CLI response")
	if name == "claude" {
		var r struct {
			Type, Result string
			Failed       bool `json:"is_error"`
			Usage        Usage
		}
		if json.Unmarshal([]byte(raw), &r) != nil || r.Type != "result" || r.Failed {
			return "", invalid
		}
		*u = r.Usage
		return cleanText(r.Result)
	}
	var answer string
	complete := false
	for line := range strings.Lines(raw) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e struct {
			Type  string
			Item  struct{ Type, Text string }
			Usage Usage
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			return "", invalid
		}
		switch e.Type {
		case "item.completed":
			if e.Item.Type == "agent_message" {
				answer = e.Item.Text
			}
		case "turn.completed":
			*u = e.Usage
			complete = true
		case "turn.failed", "error":
			return "", invalid
		}
	}
	if !complete {
		return "", invalid
	}
	return cleanText(answer)
}
