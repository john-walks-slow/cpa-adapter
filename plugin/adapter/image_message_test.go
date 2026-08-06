package adapter

import (
	"strings"
	"testing"

	"github.com/john-walks-slow/cpa-adapter/plugin/config"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tidwall/gjson"
)

func imReq(body string, model string, toFormat string) pluginapi.RequestTransformRequest {
	return pluginapi.RequestTransformRequest{
		FromFormat: "openai",
		ToFormat:   toFormat,
		Model:      model,
		Stream:     true,
		Body:       []byte(body),
	}
}

func imPlaceholder() string { return config.Default().ImageMessage.Placeholder }

func TestImageMessage_OpenAIChatStrip(t *testing.T) {
	body := `{
		"model":"deepseek-v4-flash",
		"messages":[
			{"role":"user","content":"what is this?"},
			{"role":"user","content":[
				{"type":"text","text":"check this:"},
				{"type":"image_url","image_url":{"url":"data:image/png;base64,AAA","detail":"auto"}}
			]}
		]
	}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	parts := gjson.GetBytes(out, "messages.1.content")
	if !parts.IsArray() || len(parts.Array()) != 2 {
		t.Fatalf("content should keep 2 parts, got %s", parts.Raw)
	}
	if got := parts.Array()[0].Get("type").String(); got != "text" {
		t.Errorf("first part type = %q", got)
	}
	img := parts.Array()[1]
	if img.Get("type").String() != "text" || img.Get("text").String() != imPlaceholder() {
		t.Errorf("image part not replaced: %s", img.Raw)
	}
	if img.Get("image_url").Exists() {
		t.Error("image_url should be gone")
	}
}

func TestImageMessage_OpenAIChatFieldDualCheck(t *testing.T) {
	// image_url without an explicit type must still be caught (dual-check).
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[{"image_url":{"url":"https://x/y.png"}}]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change for field-existence image")
	}
	if got := gjson.GetBytes(out, "messages.0.content.0.text").String(); got != imPlaceholder() {
		t.Errorf("placeholder = %q", got)
	}
}

func TestImageMessage_ResponsesMessageContent(t *testing.T) {
	body := `{
		"model":"deepseek-v4-flash",
		"input":[
			{"type":"message","role":"user","content":[
				{"type":"input_text","text":"look:"},
				{"type":"input_image","image_url":"https://x/y.png","detail":"high"}
			]},
			{"type":"message","role":"user","content":[{"type":"input_text","text":"plain"}]}
		]
	}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai-response"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	content := gjson.GetBytes(out, "input.0.content")
	if len(content.Array()) != 2 {
		t.Fatalf("content should keep 2 parts, got %d", len(content.Array()))
	}
	img := content.Array()[1]
	if img.Get("type").String() != "input_text" || img.Get("text").String() != imPlaceholder() {
		t.Errorf("image part not replaced: %s", img.Raw)
	}
	// second message untouched
	if got := gjson.GetBytes(out, "input.1.content.0.text").String(); got != "plain" {
		t.Errorf("plain message changed: %q", got)
	}
}

func TestImageMessage_ResponsesTopLevelInputImage(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","input":[
		{"type":"input_image","image_url":"https://x/y.png"},
		{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai-response"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	item := gjson.GetBytes(out, "input.0")
	if item.Get("type").String() != "input_text" || item.Get("text").String() != imPlaceholder() {
		t.Errorf("top-level input_image not replaced: %s", item.Raw)
	}
	if item.Get("image_url").Exists() {
		t.Error("image_url should be gone")
	}
}

func TestImageMessage_ResponsesToolResult(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","input":[
		{"type":"function_call_output","call_id":"call_1","output":[
			{"type":"input_text","text":"screenshot:"},
			{"type":"input_image","image_url":"https://x/shot.png"}
		]},
		{"type":"custom_tool_call_output","call_id":"call_2","output":[
			{"type":"input_image","image_url":"data:image/png;base64,BBB"}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai-response"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	img := gjson.GetBytes(out, "input.0.output.1")
	if img.Get("type").String() != "input_text" || img.Get("text").String() != imPlaceholder() {
		t.Errorf("tool_result image not replaced: %s", img.Raw)
	}
	custom := gjson.GetBytes(out, "input.1.output.0")
	if custom.Get("type").String() != "input_text" {
		t.Errorf("custom_tool_call_output image not replaced: %s", custom.Raw)
	}
}

func TestImageMessage_ClaudeStrip(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[
			{"type":"text","text":"describe"},
			{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"AAA"}}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "claude"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	content := gjson.GetBytes(out, "messages.0.content")
	if len(content.Array()) != 2 {
		t.Fatalf("content should keep 2 parts, got %d", len(content.Array()))
	}
	img := content.Array()[1]
	if img.Get("type").String() != "text" || img.Get("text").String() != imPlaceholder() {
		t.Errorf("claude image not replaced: %s", img.Raw)
	}
	if img.Get("source").Exists() {
		t.Error("source should be gone")
	}
}

func TestImageMessage_ClaudeToolResultNested(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[
			{"type":"text","text":"run tool"},
			{"type":"tool_result","tool_use_id":"call_1","content":[
				{"type":"text","text":"output"},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"CCC"}}
			]}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "claude"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	nested := gjson.GetBytes(out, "messages.0.content.1.content.1")
	if nested.Get("type").String() != "text" || nested.Get("text").String() != imPlaceholder() {
		t.Errorf("nested tool_result image not replaced: %s", nested.Raw)
	}
	if nested.Get("source").Exists() {
		t.Error("nested source should be gone")
	}
}

func TestImageMessage_PureImageMessageBecomesPlaceholder(t *testing.T) {
	// A message whose content array is only an image must stay non-empty.
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,DDD"}}]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	content := gjson.GetBytes(out, "messages.0.content")
	if !content.IsArray() || len(content.Array()) != 1 {
		t.Fatalf("content should stay a 1-part array, got %s", content.Raw)
	}
	if got := content.Array()[0].Get("text").String(); got != imPlaceholder() {
		t.Errorf("pure-image message placeholder = %q", got)
	}
}

func TestImageMessage_Idempotent(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[{"type":"text","text":"already plain"}]}
	]}`
	_, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("already-plain message should be untouched")
	}
}

func TestImageMessage_SecondRunNoChange(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x/y.png"}}]}
	]}`
	adapter := imageMessageAdapter{}
	req := imReq(body, "deepseek-v4-flash", "openai")
	first, changed1, err := adapter.Apply(req, defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed1 {
		t.Fatal("first run should change")
	}
	req.Body = first
	second, changed2, err := adapter.Apply(req, defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed2 {
		t.Error("second run should be a no-op")
	}
	if string(second) != string(first) {
		t.Error("body should be stable across runs")
	}
}

func TestImageMessage_CustomPlaceholder(t *testing.T) {
	cfg := defaultCfg()
	cfg.ImageMessage.Placeholder = "[IMAGE DROPPED]"
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x/y.png"}}]}
	]}`
	out, _, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := gjson.GetBytes(out, "messages.0.content.0.text").String(); got != "[IMAGE DROPPED]" {
		t.Errorf("custom placeholder = %q", got)
	}
}

func TestImageMessage_UnsupportedFormatSkipped(t *testing.T) {
	// gemini etc. are not traversed; Apply returns changed=false.
	body := `{"model":"deepseek-v4-flash","contents":[{"role":"user","parts":[{"inline_data":{"data":"AAA"}}]}]}`
	_, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "gemini"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("unsupported to_format should not change")
	}
}

func TestImageMessage_AppliesGating(t *testing.T) {
	adapter := imageMessageAdapter{}

	if !adapter.Applies(imReq(`{}`, "deepseek-v4-flash", "openai"), defaultCfg()) {
		t.Error("deepseek should apply")
	}
	if adapter.Applies(imReq(`{}`, "gpt-5", "openai"), defaultCfg()) {
		t.Error("gpt-* should be excluded by default")
	}
	if adapter.Applies(imReq(`{}`, "kimi-k2", "openai"), defaultCfg()) {
		t.Error("kimi* should not match default deepseek allowlist")
	}
	if adapter.Applies(imReq(`{}`, "claude-3-7", "openai"), defaultCfg()) {
		t.Error("claude-* should be excluded by default")
	}

	disabled := defaultCfg()
	disabled.ImageMessage.Enabled = false
	if adapter.Applies(imReq(`{}`, "deepseek-v4-flash", "openai"), disabled) {
		t.Error("disabled image_message should not apply")
	}

	masterOff := defaultCfg()
	masterOff.Enabled = false
	if adapter.Applies(imReq(`{}`, "deepseek-v4-flash", "openai"), masterOff) {
		t.Error("master disabled should not apply")
	}
}

func TestImageMessage_AppliesAcrossFormats(t *testing.T) {
	adapter := imageMessageAdapter{}
	for _, f := range []string{"openai", "openai-response", "claude"} {
		if !adapter.Applies(imReq(`{}`, "deepseek-v4-flash", f), defaultCfg()) {
			t.Errorf("should apply for to_format %q", f)
		}
	}
}

func TestImageMessage_DoesNotClobberAdjacentText(t *testing.T) {
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[
			{"type":"text","text":"before"},
			{"type":"image_url","image_url":{"url":"https://x/a.png"}},
			{"type":"text","text":"after"}
		]}
	]}`
	out, _, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "before") || !strings.Contains(string(out), "after") {
		t.Error("adjacent text parts should be preserved")
	}
}

func TestImageMessage_ClaudeDocumentNotStripped(t *testing.T) {
	// A claude `document` block carries source.type base64/url (e.g.
	// application/pdf). It is not an image and must pass through unchanged.
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[
			{"type":"text","text":"here is the pdf"},
			{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "claude"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("claude document block should not be stripped as an image")
	}
	if string(out) != body {
		t.Error("body should be unchanged for document blocks")
	}
}

func TestImageMessage_MultipleImagesInContent(t *testing.T) {
	// Multiple image parts in one content array, two of them adjacent: each is
	// replaced via its own sjson path and the text parts survive.
	body := `{"model":"deepseek-v4-flash","messages":[
		{"role":"user","content":[
			{"type":"text","text":"before"},
			{"type":"image_url","image_url":{"url":"https://x/a.png"}},
			{"type":"image_url","image_url":{"url":"https://x/b.png"}},
			{"type":"text","text":"middle"},
			{"type":"image_url","image_url":{"url":"https://x/c.png"}},
			{"type":"text","text":"after"}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	content := gjson.GetBytes(out, "messages.0.content")
	parts := content.Array()
	if len(parts) != 6 {
		t.Fatalf("content should keep 6 parts, got %d", len(parts))
	}
	for i, want := range []string{"before", imPlaceholder(), imPlaceholder(), "middle", imPlaceholder(), "after"} {
		if got := parts[i].Get("text").String(); got != want {
			t.Errorf("part %d text = %q, want %q", i, got, want)
		}
	}
}

func TestImageMessage_ResponsesMultiplePositions(t *testing.T) {
	// Image parts in several independent input[] positions (message content,
	// top-level input_image, another message) are each replaced.
	body := `{"model":"deepseek-v4-flash","input":[
		{"type":"message","role":"user","content":[
			{"type":"input_text","text":"look"},
			{"type":"input_image","image_url":"https://x/y.png"}
		]},
		{"type":"input_image","image_url":"https://x/top.png"},
		{"type":"message","role":"user","content":[
			{"type":"input_image","image_url":"https://x/z.png"},
			{"type":"input_text","text":"done"}
		]}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai-response"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected change")
	}
	for _, path := range []string{"input.0.content.1.text", "input.1.text", "input.2.content.0.text"} {
		if got := gjson.GetBytes(out, path).String(); got != imPlaceholder() {
			t.Errorf("%s = %q, want placeholder", path, got)
		}
	}
}

func TestImageMessage_ResponsesToolResultStringOutput(t *testing.T) {
	// OpenAI Responses spec: function_call_output.output is a string (not an
	// array). A string output must be left untouched, not parsed as an image
	// container.
	body := `{"model":"deepseek-v4-flash","input":[
		{"type":"function_call_output","call_id":"call_1","output":"{\"url\":\"https://x/y.png\"}"}
	]}`
	out, changed, err := imageMessageAdapter{}.Apply(imReq(body, "deepseek-v4-flash", "openai-response"), defaultCfg())
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("string function_call_output.output should not be treated as an image container")
	}
	if string(out) != body {
		t.Error("body should be unchanged for string output")
	}
}
