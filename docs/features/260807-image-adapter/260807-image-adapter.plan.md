# 260807 image_message adapter Plan

## 概述

`cpa-adapter` 新增第三个适配器 **image_message**：当上游模型不支持图像输入时，自动处理请求中的图像消息。

**本期只做 strip 模式**：把图像 part 替换为诚实占位文本（不伪装理解内容，与项目"不伪装明文"原则一致）。**describe 模式（视觉模型转文字描述）留作下期独立增量**。

与现有两个 adapter 同构：RequestNormalizer 钩子、`Applies()`/`Apply()` 接口、gjson/sjson 改 body、幂等、model glob gating。

## 用户视角

### 配置

```yaml
plugins:
  configs:
    cpa-adapter:
      enabled: true
      image_message:
        enabled: true
        models: ["deepseek*"]             # 不支持图像的模型 glob；空=不启用
        exclude_models: ["gpt-*", "claude-*", "gemini-*"]  # 视觉原生模型，防误伤
        placeholder: "[image omitted: model does not support vision]"  # strip 占位文本
```

### 行为

- **strip 模式**：`messages[].content[].image_url` / `input_image` / `image` part → 替换为占位文本。消息结构不塌缩（content 数组保留其它文本），纯图像消息变占位文本。
- **幂等**：已是文本/占位的 part 不重复处理；二次执行返回 changed=false。
- **可观测**：`/adapter/apply-count` 计入 hits/skips/idle。

## 三种目标格式的图像 part 形态（已核实）

| ToFormat | 位置 | 识别 | 替换为 |
|----------|------|------|--------|
| `openai` | `messages[].content[]` | `type=="image_url"` 或 `image_url` 字段存在 | `{type:"text", text:"<占位>"}` |
| `openai-response` | `input[].content[]` + 顶层独立 `input_image` item + `function_call_output/custom_tool_call_output.output[]` | `type=="input_image"` 或 `input_image` 字段存在 | message 内换 `input_text`；独立 item 换 `input_text` item；tool_result 内换 `input_text` |
| `claude` | `messages[].content[]`（`system[]` 一般无图） | `type=="image"` 或 `source` 含图像，并递归 `tool_result.content[]` 嵌套 | `{type:"text", text:"<占位>"}` |

图像 part 识别复用 host `isOpenAIImageToolResultPart` 的思路：`type` 名（`image`/`image_url`/`input_image`）+ 字段存在性（`image_url`/`input_image`/`source.base64|url`）双判。

## 架构

```
plugin/
  capabilities.go         ConfigField 增 image_message 声明
  adapter/
    image_message.go      adapter-3 实现（新）
    image_message_test.go
    registry.go           追加 imageMessageAdapter
  config/config.go        增 ImageMessageConfig
```

### adapter 接口（沿用）

```go
type adapter interface {
    Name() string
    Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool
    Apply(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, changed bool, err error)
}
```

### Applies gating

- `cfg.Enabled && cfg.ImageMessage.Enabled`
- 图像可出现在三种 ToFormat（`openai`/`openai-response`/`claude`）——不按 format 过滤（区别于前两个 adapter 的单一 format）
- `config.MatchesGlobs(req.Model, cfg.ImageMessage.Models)` 且不命中 `ExcludeModels`

### Apply 流程

1. 按 ToFormat 选择图像遍历器（chat / responses / claude）
2. 遍历所有图像 part，收集位置 + 图像内容（`imageRef{path, kind, src}`）
3. strip 模式：全部替换为占位文本（`placeholder`，空则用默认）
4. 至少一条改动才写回 body；已是文本不重复处理（幂等）

### 基础设施（为 describe 可复用）

图像 part 的识别与定位抽象成可复用的遍历/收集结构：

- `isImagePart(gjson.Result) bool`：图像识别（type 名 + 字段存在性双判）
- `collectImageParts(body, toFormat) []imageRef`：按协议分发遍历，返回 sjson path + 替换 part 形状（`imageTextOpenAI`/`imageTextResponses`）+ 图像引用（data URL / https URL）
- 下期 describe 只在识别到图像时加"调视觉模型"一步，替换为描述文本，不重写遍历层

## 配置字段（ConfigField 声明）

- `image_message.enabled` / `.models` / `.exclude_models` / `.placeholder`

## 实现步骤

1. `config/config.go` + test：新增 `ImageMessageConfig` + 默认值（models 默认 `["deepseek*"]`，exclude 默认 `["gpt-*","claude-*","gemini-*"]`，placeholder 默认 `[image omitted: model does not support vision]`）
2. `adapter/image_message.go`：图像遍历（三种格式）+ strip 替换 + 幂等 + 纯图消息空 content 处理
3. `adapter/registry.go`：追加 `imageMessageAdapter`
4. `capabilities.go`：ConfigField 声明
5. 单测覆盖：三种格式识别+替换 fixture、幂等二次执行、gating（命中/不命中、exclude）、纯图消息空 content、claude tool_result 嵌套、自定义 placeholder、不支持的格式跳过
6. README + config.example.yaml + AGENTS.md 更新
7. `make test` + `go vet` + c-shared 构建验证

## 测试策略

- 单测：三种格式 fixture 断言替换结果、幂等二次执行、gating、纯图消息空 content、claude tool_result 嵌套
- 不做真机测试（用户负责）

## 下期（describe 模式，独立增量）

- 新增 `describe.go`：视觉请求构造 + `host.model.execute` 回调调用 + 缓存 + 失败降级 strip
- `plugin.go` / `lifecycle.go`：保存 host_api + 回调封装（`MethodHostModelExecute`）
- 配置新增 `image_message.mode` / `image_message.describe.*`（model/prompt/max_tokens/timeout_ms/concurrency/max_images/cache）
- 复用本期 `collectImageParts` / `isImagePart` / `imageTextPartRaw` 遍历层，只替换写入文本

## 非目标（本期）

- 不做 describe（视觉模型转描述）
- 不做图像 resizing/压缩
- 不做流式 describe
- 不修改 host（能力判定走 allowlist 是 SDK 接口限制下的务实选择）
