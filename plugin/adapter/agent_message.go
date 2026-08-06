package adapter

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type agentMessageAdapter struct{}

func (agentMessageAdapter) Name() string { return "agent_message" }

func (agentMessageAdapter) Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool {
	if !cfg.Enabled || !cfg.AgentMessage.Enabled {
		return false
	}
	if !formatMatches(req.ToFormat, cfg.AgentMessage.ToFormats, "openai-response") {
		return false
	}
	if config.MatchesGlobs(req.Model, cfg.AgentMessage.ExcludeModels) {
		return false
	}
	if !config.MatchesGlobs(req.Model, cfg.AgentMessage.Models) {
		return false
	}
	return true
}

// Apply rewrites Responses `agent_message` items into standard
// `message`/`role=user` items whose content is a single input_text built from
// the collectable text payloads of the original item.
//
// Opaque or undecryptable encrypted_content (null / non-string / missing) is
// NOT synthesized as plaintext: such items are left untouched so the upstream
// can reject them explicitly rather than receive a fabricated message.
func (a agentMessageAdapter) Apply(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, bool, error) {
	body := req.Body
	input := gjson.GetBytes(body, "input")
	if !input.Exists() || !input.IsArray() {
		return body, false, nil
	}

	arr := input.Array()
	changed := false
	for i := range arr {
		item := arr[i]
		if strings.TrimSpace(item.Get("type").String()) != "agent_message" {
			continue
		}
		content := item.Get("content")
		if !content.Exists() || !content.IsArray() {
			continue
		}

		text, convertible := collectAgentMessageText(content.Array())
		if !convertible {
			continue
		}
		if strings.TrimSpace(text) == "" {
			continue
		}

		replacement, err := buildUserMessageRaw(text)
		if err != nil {
			return body, false, err
		}
		path := "input." + strconv.Itoa(i)
		updated, err := sjson.SetRawBytes(body, path, replacement)
		if err != nil {
			return body, false, err
		}
		body = updated
		changed = true
	}
	return body, changed, nil
}

// collectAgentMessageText walks the agent_message content array and returns
// the concatenated plaintext plus a convertible flag. convertible is false
// when the content carries an opaque encrypted_content (non-string / null)
// that we cannot safely turn into text.
func collectAgentMessageText(parts []gjson.Result) (string, bool) {
	var texts []string
	for _, part := range parts {
		partType := strings.TrimSpace(part.Get("type").String())
		switch partType {
		case "input_text":
			t := strings.TrimSpace(part.Get("text").String())
			if t != "" {
				texts = append(texts, t)
			}
		case "encrypted_content":
			enc := part.Get("encrypted_content")
			if !enc.Exists() {
				continue
			}
			if enc.Type != gjson.String {
				// null or non-string: opaque, cannot synthesize plaintext.
				return "", false
			}
			t := strings.TrimSpace(enc.String())
			if t != "" {
				texts = append(texts, t)
			}
		default:
			t := strings.TrimSpace(part.Get("text").String())
			if t != "" {
				texts = append(texts, t)
			}
		}
	}
	// Trim trailing newlines on each segment before joining so adjacent
	// input_text/encrypted_content parts don't produce double blank lines.
	for i := range texts {
		texts[i] = strings.TrimRight(texts[i], "\n")
	}
	return strings.Join(texts, "\n"), true
}

// buildUserMessageRaw marshals the replacement Responses item to raw JSON.
func buildUserMessageRaw(text string) ([]byte, error) {
	item := map[string]any{
		"type": "message",
		"role": "user",
		"content": []map[string]string{
			{"type": "input_text", "text": text},
		},
	}
	return json.Marshal(item)
}
