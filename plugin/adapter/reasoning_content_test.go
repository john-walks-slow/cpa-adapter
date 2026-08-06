package adapter

import (
	"strings"
	"testing"

	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
)

func rcReq(body string, model string) pluginapi.RequestTransformRequest {
	return pluginapi.RequestTransformRequest{
		FromFormat: "claude",
		ToFormat:   "openai",
		Model:      model,
		Stream:     true,
		Body:       []byte(body),
	}
}

func defaultCfg() config.Config { return config.Default() }

func TestReasoningContent_FallbackAdded(t *testing.T) {
	body := `{
		"model":"deepseek-reasoner",
		"messages":[
			{"role":"user","content":"read main.go"},
			{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"package main"}
		]
	}`
	out, changed, err := reasoningContentAdapter{}.Apply(rcReq(body, "deepseek-reasoner"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	got := gjson.GetBytes(out, "messages.1.reasoning_content").String()
	if got != "[reasoning unavailable]" {
		t.Errorf("fallback = %q", got)
	}
}

func TestReasoningContent_ReuseLatest(t *testing.T) {
	body := `{
		"model":"deepseek-reasoner",
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","reasoning_content":"thinking A","content":"ok"},
			{"role":"user","content":"now call a tool"},
			{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f"}}]}
		]
	}`
	out, _, err := reasoningContentAdapter{}.Apply(rcReq(body, "deepseek-reasoner"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	got := gjson.GetBytes(out, "messages.3.reasoning_content").String()
	if !strings.Contains(got, "thinking A") {
		t.Errorf("expected reuse of latest reasoning, got %q", got)
	}
}

func TestReasoningContent_Idempotent(t *testing.T) {
	body := `{
		"model":"deepseek-reasoner",
		"messages":[
			{"role":"assistant","reasoning_content":"already here","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"f"}}]}
		]
	}`
	out, changed, err := reasoningContentAdapter{}.Apply(rcReq(body, "deepseek-reasoner"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("expected no change when reasoning already present")
	}
	if string(out) != body {
		t.Error("body should be unchanged")
	}
}

func TestReasoningContent_SkipsAssistantWithoutToolCalls(t *testing.T) {
	body := `{
		"model":"deepseek-reasoner",
		"messages":[
			{"role":"assistant","content":"plain text turn"}
		]
	}`
	_, changed, err := reasoningContentAdapter{}.Apply(rcReq(body, "deepseek-reasoner"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("plain assistant turn should not be modified")
	}
}

func TestReasoningContent_AppliesGating(t *testing.T) {
	rc := reasoningContentAdapter{}
	body := `{"model":"gpt-5","messages":[{"role":"assistant","content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"f"}}]}]}`
	if rc.Applies(rcReq(body, "gpt-5"), defaultCfg()) {
		t.Error("gpt-5 should not match default deepseek allowlist")
	}
	wrongFormat := defaultCfg()
	wrongFormat.ReasoningContent.ToFormats = []string{"claude"}
	if rc.Applies(rcReq(body, "deepseek-reasoner"), wrongFormat) {
		t.Error("wrong to_format should not apply")
	}
}
