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

// defaultImagePlaceholder is the strip placeholder used when the configuration
// leaves it empty. It is honest about the omission (never fakes image content),
// matching the project's "don't fabricate plaintext" convention.
const defaultImagePlaceholder = "[image omitted: model does not support vision]"

type imageMessageAdapter struct{}

func (imageMessageAdapter) Name() string { return "image_message" }

func (imageMessageAdapter) Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool {
	if !cfg.Enabled || !cfg.ImageMessage.Enabled {
		return false
	}
	if config.MatchesGlobs(req.Model, cfg.ImageMessage.ExcludeModels) {
		return false
	}
	if !config.MatchesGlobs(req.Model, cfg.ImageMessage.Models) {
		return false
	}
	// Images can appear in any translated target protocol
	// (openai / openai-response / claude), so no format filter here.
	return true
}

// Apply replaces every image part in the translated payload with the configured
// placeholder text. Text parts are preserved (structure does not collapse);
// running again finds no image parts and returns changed=false.
func (a imageMessageAdapter) Apply(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, bool, error) {
	body := req.Body
	placeholder := strings.TrimSpace(cfg.ImageMessage.Placeholder)
	if placeholder == "" {
		placeholder = defaultImagePlaceholder
	}

	refs := collectImageParts(body, req.ToFormat)
	if len(refs) == 0 {
		return body, false, nil
	}

	out := body
	changed := false
	for _, ref := range refs {
		raw, err := imageTextPartRaw(ref.kind, placeholder)
		if err != nil {
			return body, false, err
		}
		updated, err := sjson.SetRawBytes(out, ref.path, raw)
		if err != nil {
			return body, false, err
		}
		out = updated
		changed = true
	}
	return out, changed, nil
}

// imageTextKind selects the replacement part shape for a target protocol.
type imageTextKind int

const (
	// imageTextOpenAI writes {"type":"text","text":...}, used by openai chat
	// content arrays and claude content arrays.
	imageTextOpenAI imageTextKind = iota
	// imageTextResponses writes {"type":"input_text","text":...}, used by
	// openai-response message content, top-level input items, and
	// function_call_output.output[].
	imageTextResponses
)

// imageRef is one located image part. path is the sjson path to write; kind
// selects the replacement part shape; src carries the image URL/data URL for
// the upcoming describe mode (unused by strip).
type imageRef struct {
	path string
	kind imageTextKind
	src  string
}

// collectImageParts locates every image part in a translated provider payload,
// dispatching on the target protocol. It is the reusable traversal layer:
// describe mode later only swaps the written text, not this walker.
func collectImageParts(body []byte, toFormat string) []imageRef {
	switch strings.TrimSpace(toFormat) {
	case "openai":
		return collectOpenAIChatImages(body)
	case "openai-response":
		return collectOpenAIResponsesImages(body)
	case "claude":
		return collectClaudeImages(body)
	}
	return nil
}

// isImagePart reports whether a content part carries an image payload.
// Mirrors the host's isOpenAIImageToolResultPart double-check: a type name in
// {image, image_url, input_image} OR an image-specific field existing
// (image_url / input_image, plus the claude source.base64|url payload).
func isImagePart(item gjson.Result) bool {
	if !item.IsObject() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(item.Get("type").String())) {
	case "image", "image_url", "input_image":
		return true
	}
	if item.Get("image_url").Exists() || item.Get("input_image").Exists() {
		return true
	}
	source := item.Get("source")
	if source.IsObject() {
		switch strings.ToLower(strings.TrimSpace(source.Get("type").String())) {
		case "base64", "url":
			return true
		}
	}
	return false
}

// imagePartSrc extracts a textual image reference (data URL / https URL) from
// a located image part, for the future describe mode.
func imagePartSrc(item gjson.Result) string {
	if url := item.Get("image_url"); url.Exists() {
		if url.IsObject() {
			return url.Get("url").String()
		}
		return url.String()
	}
	if iu := item.Get("input_image"); iu.Exists() {
		if iu.IsObject() {
			return iu.Get("url").String()
		}
		return iu.String()
	}
	if u := item.Get("url"); u.Exists() {
		return u.String()
	}
	if source := item.Get("source"); source.IsObject() {
		if u := source.Get("url"); u.Exists() {
			return u.String()
		}
		if data := source.Get("data"); data.Exists() {
			return "data:" + source.Get("media_type").String() + ";base64," + data.String()
		}
	}
	return ""
}

// collectOpenAIChatImages walks messages[].content[] image parts (openai chat).
func collectOpenAIChatImages(body []byte) []imageRef {
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return nil
	}
	arr := messages.Array()
	var refs []imageRef
	for i := range arr {
		content := arr[i].Get("content")
		if !content.Exists() || !content.IsArray() {
			continue
		}
		parts := content.Array()
		for j := range parts {
			if !isImagePart(parts[j]) {
				continue
			}
			refs = append(refs, imageRef{
				path: "messages." + strconv.Itoa(i) + ".content." + strconv.Itoa(j),
				kind: imageTextOpenAI,
				src:  imagePartSrc(parts[j]),
			})
		}
	}
	return refs
}

// collectOpenAIResponsesImages walks the responses input[] items: message
// content parts, top-level input_image items, and function_call_output /
// custom_tool_call_output output[] parts (tool results).
func collectOpenAIResponsesImages(body []byte) []imageRef {
	input := gjson.GetBytes(body, "input")
	if !input.Exists() || !input.IsArray() {
		return nil
	}
	arr := input.Array()
	var refs []imageRef
	for i := range arr {
		item := arr[i]
		switch strings.TrimSpace(item.Get("type").String()) {
		case "message":
			content := item.Get("content")
			if !content.Exists() || !content.IsArray() {
				continue
			}
			parts := content.Array()
			for j := range parts {
				if !isImagePart(parts[j]) {
					continue
				}
				refs = append(refs, imageRef{
					path: "input." + strconv.Itoa(i) + ".content." + strconv.Itoa(j),
					kind: imageTextResponses,
					src:  imagePartSrc(parts[j]),
				})
			}
		case "input_image":
			refs = append(refs, imageRef{
				path: "input." + strconv.Itoa(i),
				kind: imageTextResponses,
				src:  imagePartSrc(item),
			})
		case "function_call_output", "custom_tool_call_output":
			output := item.Get("output")
			if !output.Exists() || !output.IsArray() {
				continue
			}
			parts := output.Array()
			for j := range parts {
				if !isImagePart(parts[j]) {
					continue
				}
				refs = append(refs, imageRef{
					path: "input." + strconv.Itoa(i) + ".output." + strconv.Itoa(j),
					kind: imageTextResponses,
					src:  imagePartSrc(parts[j]),
				})
			}
		}
	}
	return refs
}

// collectClaudeImages walks messages[].content[] image blocks, recursing into
// tool_result.content so tool-output screenshots are covered.
func collectClaudeImages(body []byte) []imageRef {
	messages := gjson.GetBytes(body, "messages")
	if !messages.Exists() || !messages.IsArray() {
		return nil
	}
	arr := messages.Array()
	var refs []imageRef
	for i := range arr {
		content := arr[i].Get("content")
		if !content.Exists() || !content.IsArray() {
			continue
		}
		collectClaudeContent(content.Array(), "messages."+strconv.Itoa(i)+".content", &refs)
	}
	return refs
}

// collectClaudeContent walks one claude content array, recursing into
// tool_result blocks whose own content array may nest further images.
func collectClaudeContent(parts []gjson.Result, base string, refs *[]imageRef) {
	for j := range parts {
		path := base + "." + strconv.Itoa(j)
		part := parts[j]
		if isImagePart(part) {
			*refs = append(*refs, imageRef{
				path: path,
				kind: imageTextOpenAI,
				src:  imagePartSrc(part),
			})
			continue
		}
		if strings.TrimSpace(part.Get("type").String()) != "tool_result" {
			continue
		}
		nested := part.Get("content")
		if nested.Exists() && nested.IsArray() {
			collectClaudeContent(nested.Array(), path+".content", refs)
		}
	}
}

// imageTextPartRaw marshals a text part carrying the placeholder (strip) or a
// description (future describe mode).
func imageTextPartRaw(kind imageTextKind, text string) ([]byte, error) {
	partType := "text"
	if kind == imageTextResponses {
		partType = "input_text"
	}
	return json.Marshal(map[string]string{"type": partType, "text": text})
}
