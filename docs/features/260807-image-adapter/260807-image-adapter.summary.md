# 260807 image_message adapter Summary

## 背景

CLIProxyAPI 网关层 c-shared 插件的第三个 adapter。Codex/Claude 客户端可以把截图、图片粘贴进对话；当这些请求被翻译后投递给**纯文本模型**（如 DeepSeek 官方托管 API），上游会在解析层直接 400 硬失败（`image_url is only supported by certain models` / Anthropic `invalid_request_error`），甚至触发 host 的 auth-profile cooldown 把整个会话后续文本消息也拒掉（openclaw #67634 警示）。

本期目标：实现 **strip 模式**——把不支持视觉的上游模型请求中的图像 part 替换为诚实占位文本。describe 模式（视觉模型转描述）留作下期独立增量。

## 交付内容

### 代码

- `plugin/config/config.go`：新增 `ImageMessageConfig{Enabled, Models, ExcludeModels, Placeholder}`。默认 `models=["deepseek*"]`、`exclude_models=["gpt-*","claude-*","gemini-*"]`、`placeholder="[image omitted: model does not support vision]"`；Load 时空 placeholder 回落默认。
- `plugin/adapter/image_message.go`（新增）：adapter-3 实现。
  - `collectImageParts(body, toFormat)`：按目标协议分发三种图像遍历器。
  - `isImagePart`：图像识别双判（type 名 `image`/`image_url`/`input_image` + 字段存在性 `image_url`/`input_image`/`source.base64|url`），复用 host `isOpenAIImageToolResultPart` 思路。
  - 三种遍历器：openai chat `messages[].content[]`；openai-response `message content[]` + 顶层独立 `input_image` item + `function_call_output/custom_tool_call_output.output[]`；claude `messages[].content[]` 递归 `tool_result.content[]`。
  - `imageRef{path, kind, src}` 结构 + `imageTextPartRaw` 写回：openai/claude 用 `{"type":"text"}`，openai-response 用 `{"type":"input_text"}`。
  - 结构不塌缩（content 数组保留其它文本），纯图消息变占位文本，幂等（二次执行 changed=false）。
- `plugin/adapter/registry.go`：注册 `imageMessageAdapter{}`（顺序 reasoning → agent_message → image_message）。
- `plugin/capabilities.go`：ConfigField 增 `image_message` 声明。

### 测试（37 passed，含 -race）

- 三种格式识别+替换 fixture、field-existence 双判、responses 顶层独立 input_image、responses tool_result、claude tool_result 嵌套、纯图消息空 content、幂等二次执行、自定义 placeholder、不支持格式跳过、gating（命中/不命中/exclude/disabled/master off）、跨格式 Applies、相邻文本保留。
- config 默认值 + override 测试。

### 文档

- `plugin/docs/config.example.yaml`、`README.md`、`AGENTS.md` 更新（新增 image_message 配置段 + 行为说明 + 设计决策）。
- `docs/features/260807-image-adapter/260807-image-adapter.plan.md` 更新为"本期 strip、describe 下期"范围。
- 本 summary + validation 文档。

## 验证

- `go build ./...` 通过；`go test ./... -race` 37 passed；`go vet ./...` 通过；`CGO_ENABLED=1 go build -buildmode=c-shared` 产出 `bin/cpa-adapter.dll` 成功。
- 实机验证按 leader 授权跳过，验证项汇总在 `260807-image-adapter.validation.md`，用户回电脑后补验。

## 关键设计决策

- **不按 format 过滤**：图像可出现在三种目标协议，区别于前两个 adapter 的单一 format。`Applies` 只做 enabled + model allowlist/exclude。
- **保守默认**：allowlist `deepseek*`（纯文本），exclude `gpt-*`/`claude-*`/`gemini-*`（视觉原生，防误伤）。
- **遍历层为 describe 可复用**：`collectImageParts`/`isImagePart`/`imageTextPartRaw` 抽象为可复用结构，下期 describe 只加"调视觉模型"一步，不重写遍历层。
- **占位不伪装**：占位文本明确"不支持视觉"，不伪造图像内容，与项目"不伪装明文"原则一致。

## 风险与后续

- describe 模式（下期）：需新增 host 回调通道（`MethodHostModelExecute`）、`plugin.go`/`lifecycle.go` 保存 host_api、describe 配置项、缓存与降级。本期已在代码注释和 AGENTS.md 中标记复用点。
- 模型能力判断仍靠配置 allowlist（SDK 接口限制下拿不到 provider 元数据），保守默认 + exclude 双保险。
