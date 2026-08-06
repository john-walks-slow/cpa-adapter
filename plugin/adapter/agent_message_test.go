package adapter

import (
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
)

func amReq(body string, model string) pluginapi.RequestTransformRequest {
	return pluginapi.RequestTransformRequest{
		FromFormat: "openai-response",
		ToFormat:   "openai-response",
		Model:      model,
		Stream:     true,
		Body:       []byte(body),
	}
}

func TestAgentMessage_PlaintextFold(t *testing.T) {
	body := `{
		"model":"deepseek-v4-flash",
		"input":[
			{"type":"agent_message","author":"/root","recipient":"/root/worker","content":[
				{"type":"input_text","text":"Message Type: NEW_TASK\nTask name: /root/worker\nSender: /root\nPayload:"},
				{"type":"encrypted_content","encrypted_content":"Reply with the single word PONG"}
			]}
		]
	}`
	out, changed, err := agentMessageAdapter{}.Apply(amReq(body, "deepseek-v4-flash"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	first := gjson.GetBytes(out, "input.0")
	if first.Get("type").String() != "message" {
		t.Errorf("type = %q want message", first.Get("type").String())
	}
	if first.Get("role").String() != "user" {
		t.Errorf("role = %q want user", first.Get("role").String())
	}
	text := first.Get("content.0.text").String()
	if !strings.Contains(text, "PONG") || !strings.Contains(text, "NEW_TASK") {
		t.Errorf("folded text missing parts: %q", text)
	}
	// No leftover encrypted_content.
	if first.Get("content.1.type").String() == "encrypted_content" {
		t.Error("encrypted_content should be folded into text")
	}
}

func TestAgentMessage_OpaqueEncryptedPreserved(t *testing.T) {
	body := `{
		"model":"deepseek-v4-flash",
		"input":[
			{"type":"agent_message","content":[
				{"type":"encrypted_content","encrypted_content":null}
			]}
		]
	}`
	out, changed, err := agentMessageAdapter{}.Apply(amReq(body, "deepseek-v4-flash"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("opaque encrypted_content must not be converted")
	}
	if string(out) != body {
		t.Error("body should be unchanged for opaque content")
	}
}

func TestAgentMessage_Idempotent(t *testing.T) {
	body := `{
		"model":"deepseek-v4-flash",
		"input":[
			{"type":"message","role":"user","content":[{"type":"input_text","text":"already plain"}]}
		]
	}`
	_, changed, err := agentMessageAdapter{}.Apply(amReq(body, "deepseek-v4-flash"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("already-plain message should be untouched")
	}
}

func TestAgentMessage_ExcludeGPT(t *testing.T) {
	am := agentMessageAdapter{}
	body := `{"model":"gpt-5.6","input":[{"type":"agent_message","content":[{"type":"input_text","text":"x"}]}]}`
	if am.Applies(amReq(body, "gpt-5.6"), defaultCfg()) {
		t.Error("gpt-* should be excluded by default")
	}
	if !am.Applies(amReq(body, "deepseek-v4-flash"), defaultCfg()) {
		t.Error("deepseek should apply")
	}
}

func TestAgentMessage_NonResponsesSkipped(t *testing.T) {
	am := agentMessageAdapter{}
	body := `{"model":"deepseek-v4-flash","messages":[]}`
	req := amReq(body, "deepseek-v4-flash")
	req.ToFormat = "openai"
	_, changed, err := am.Apply(req, defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("non-responses format should not change")
	}
}
