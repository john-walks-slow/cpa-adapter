package adapter

import (
	"strings"

	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type reasoningContentAdapter struct{}

func (reasoningContentAdapter) Name() string { return "reasoning_content" }

func (reasoningContentAdapter) Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool {
	if !cfg.Enabled || !cfg.ReasoningContent.Enabled {
		return false
	}
	if !formatMatches(req.ToFormat, cfg.ReasoningContent.ToFormats, "openai") {
		return false
	}
	if !config.MatchesGlobs(req.Model, cfg.ReasoningContent.Models) {
		return false
	}
	return true
}

// Apply ensures every assistant message carrying tool_calls has a non-empty
// reasoning_content. Missing or blank values are filled with the most recent
// non-empty reasoning across the conversation (when ReuseLatestReasoning) or
// the configured fallback otherwise. Existing non-empty values are preserved.
func (a reasoningContentAdapter) Apply(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, bool, error) {
	body := req.Body
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return body, false, nil
	}

	arr := messages.Array()
	// First pass: find the most recent non-empty reasoning_content.
	latestReasoning := ""
	if cfg.ReasoningContent.ReuseLatestReasoning {
		for i := range arr {
			msg := arr[i]
			if strings.TrimSpace(msg.Get("role").String()) != "assistant" {
				continue
			}
			r := msg.Get("reasoning_content")
			if r.Exists() && strings.TrimSpace(r.String()) != "" {
				latestReasoning = r.String()
			}
		}
	}

	fallback := cfg.ReasoningContent.Fallback
	if strings.TrimSpace(fallback) == "" {
		fallback = "[reasoning unavailable]"
	}

	changed := false
	for i := range arr {
		msg := arr[i]
		if strings.TrimSpace(msg.Get("role").String()) != "assistant" {
			continue
		}
		toolCalls := msg.Get("tool_calls")
		if !toolCalls.Exists() || !toolCalls.IsArray() || len(toolCalls.Array()) == 0 {
			continue
		}
		existing := msg.Get("reasoning_content")
		if existing.Exists() && strings.TrimSpace(existing.String()) != "" {
			continue
		}
		value := latestReasoning
		if strings.TrimSpace(value) == "" {
			value = fallback
		}
		path := "messages." + itoa(i) + ".reasoning_content"
		updated, err := sjson.SetBytes(body, path, value)
		if err != nil {
			return body, false, err
		}
		body = updated
		changed = true
	}
	return body, changed, nil
}

// itoa returns the decimal representation of a non-negative int without
// pulling in strconv for a hot path.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	pos := len(buf)
	neg := i < 0
	if neg {
		i = -i
	}
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}
