package main

import (
	"encoding/json"
	"testing"

	"github.com/john-walks-slow/cpa-adapter/plugin/adapter"
	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
)

func TestNormalizeRequest_NoOp_EmptyResult(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	p.ready = true

	// Plain payload with no tool_calls / no agent_message -> no change.
	body := `{"model":"deepseek-v4-flash","messages":[{"role":"user","content":"hi"}]}`
	req := mustJSON(t, pluginapi.RequestTransformRequest{
		FromFormat: "claude",
		ToFormat:   "openai",
		Model:      "deepseek-v4-flash",
		Body:       []byte(body),
	})
	raw, err := p.handleNormalizeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                        `json:"ok"`
		Result pluginapi.PayloadResponse   `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal: %v\nraw=%s", err, raw)
	}
	if !env.OK {
		t.Fatal("not ok")
	}
	// No-op returns empty struct{} -> PayloadResponse.Body is nil.
	if len(env.Result.Body) != 0 {
		t.Errorf("expected no-op, got body: %s", env.Result.Body)
	}
}

func TestNormalizeRequest_RewritesReasoningContent(t *testing.T) {
	p := &pluginState{regs: adapter.NewRegistry(), cfg: config.Default()}
	p.ready = true

	body := `{"model":"deepseek-reasoner","messages":[
		{"role":"user","content":"read main.go"},
		{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{}"}}]}
	]}`
	req := mustJSON(t, pluginapi.RequestTransformRequest{
		FromFormat: "claude",
		ToFormat:   "openai",
		Model:      "deepseek-reasoner",
		Body:       []byte(body),
	})
	raw, err := p.handleNormalizeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                        `json:"ok"`
		Result pluginapi.PayloadResponse   `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal: %v\nraw=%s", err, raw)
	}
	if len(env.Result.Body) == 0 {
		t.Fatal("expected rewritten body")
	}
	got := gjson.GetBytes(env.Result.Body, "messages.1.reasoning_content").String()
	if got == "" {
		t.Error("reasoning_content not backfilled")
	}
}

func TestNormalizeRequest_Disabled(t *testing.T) {
	cfg := config.Default()
	cfg.Enabled = false
	p := &pluginState{regs: adapter.NewRegistry(), cfg: cfg}
	p.ready = true

	body := `{"model":"deepseek-reasoner","messages":[{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f"}}]}]}`
	req := mustJSON(t, pluginapi.RequestTransformRequest{
		ToFormat: "openai",
		Model:    "deepseek-reasoner",
		Body:     []byte(body),
	})
	raw, err := p.handleNormalizeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                          `json:"ok"`
		Result pluginapi.PayloadResponse     `json:"result"`
	}
	_ = json.Unmarshal(raw, &env)
	if len(env.Result.Body) != 0 {
		t.Error("disabled plugin should be no-op")
	}
}

func TestHandleMethod_NormalizeDispatch(t *testing.T) {
	global.regs = adapter.NewRegistry()
	global.cfg = config.Default()
	global.ready = true
	defer func() { global.ready = false }()

	body := `{"model":"deepseek-reasoner","messages":[{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f"}}]}]}`
	req := mustJSON(t, pluginapi.RequestTransformRequest{
		ToFormat: "openai",
		Model:    "deepseek-reasoner",
		Body:     []byte(body),
	})
	raw, err := handleMethod(pluginabi.MethodRequestNormalize, req)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                          `json:"ok"`
		Result pluginapi.PayloadResponse     `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if !env.OK || len(env.Result.Body) == 0 {
		t.Fatalf("dispatch failed: %s", raw)
	}
}
