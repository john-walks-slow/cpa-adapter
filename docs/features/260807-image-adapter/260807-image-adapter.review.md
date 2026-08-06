# 检视报告

## 概要

检视范围：提交 `195a902`（image_message adapter v0.2.0，strip 模式）。核对 `plugin/adapter/image_message.go`（297 行）及其测试、`config.go`/`config_test.go`、`registry.go`、`capabilities.go`、`config.example.yaml`，并对照 host SDK（CLIProxyAPI v7.2.121）的实际翻译器产物与 RequestNormalizer 契约做交叉验证。整体评价：实现质量高，严格沿用既有 adapter 模式（Name/Applies/Apply、gjson/sjson、幂等、glob gating、保守默认），三种格式遍历基本完整、替换形状正确、幂等与 gating 正确。发现 1 处值得修复的识别过宽问题（claude `document` 块被误判为图像）与若干测试覆盖缺口，无阻塞问题。

## 需求对齐

- 满足 plan：本期仅 strip、describe 留待下期；openai / openai-response / claude 三种格式遍历；结构不塌缩、纯图消息变占位；幂等（二次执行 changed=false）；model glob allowlist + exclude gating；保守默认（`deepseek*` / `gpt-*`,`claude-*`,`gemini-*`）；遍历层（`collectImageParts`/`isImagePart`/`imageTextPartRaw`）按 describe 可复用设计。
- 与 host SDK 契约兼容：`callRequestNormalizer`（adapters_usage_translation.go:289）在插件返回 error 或空 body 时保留原 body，插件 `Registry.Normalize` 的 error/empty 路径符合该契约；`isImagePart` 与 host `isOpenAIImageToolResultPart`（openai_compat_tool_results.go:152-162）一致并扩展了 claude `source` 检查；三种格式形状与 SDK 翻译器产出（openai→claude 的 tool_result 嵌套 `type:"image"`、claude→openai-responses 与 codex→openai-responses 的 `input_image`/`custom_tool_call_output`）吻合。
- 偏差：
  1. `isImagePart` 的 `source` 双判比 plan 语义（`type=="image"` 或 source 含图像）更宽，会把 claude `document` 块误判为图像（见 S1）。
  2. 与前两个 adapter 不同，`image_message` 无 `to_formats` 配置且 `Applies` 不按 format 过滤——符合 plan"三种 ToFormat 都适用"，但对 gemini 等未支持的 to_format 也会 Applies（实际 no-op，仅计数语义问题，见 N4）。
  3. 文档（README / AGENTS.md / config.example.yaml）与实现一致；提交标题标 v0.2.0 但插件 metadata Version 仍为 0.1.0（见 N1）。

## 阻塞问题

无。

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |

## 建议修改

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |
| S1 | `plugin/adapter/image_message.go:122-128`（`isImagePart` 的 `source` 检查） | `source.type ∈ {base64, url}` 双判会把 claude `document` 块误判为图像。Claude document block 的 `source.type` 同为 `base64`/`url`（已核实 SDK openai→claude 翻译器产出 `{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":...}}`）。这类块会被整体替换为 `[image omitted: model does not support vision]`，占位文案对 document 不诚实，违反项目"不伪装"原则；describe 阶段会把 PDF 当图送去视觉模型，误导后续路由。 | 将 `source` 双判限定为 part 的 `type` 为 `image` 或缺失/空的情形；对 `type=="document"` 等已知非图像类型显式排除。 |
| S2 | `plugin/adapter/image_message_test.go` | 无 claude `document` 块不应被 strip 的回归测试（当前行为会误 strip）。 | 新增 fixture：claude `type:"document"` + `source.base64`，断言 Apply 返回 changed=false、body 不变。 |
| S3 | `plugin/adapter/image_message_test.go` | 同一 content 数组含多个图像（路径索引独立性）、以及"responses 顶层 input_image 与 message 内图像并存"两种场景未覆盖。 | 增加"同一 content 数组两个 image part（含相邻）"与"input 数组多个位置各含图"用例，断言全部替换且 sjson 路径正确、相邻文本保留。 |
| S4 | `plugin/adapter/image_message_test.go` | 若干识别/分支未覆盖：claude `source.type:"url"` 变体；responses `input_image` 仅含 `file_id`；openai chat `content` 为 string（应跳过）；`Applies` 在 `models` 为空（空=不启用）时返回 false。 | 逐一补对应用例，覆盖双判第二分支与保守 gating 边界。 |

## 非阻塞问题

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |
| N1 | `plugin/capabilities.go:26` vs 提交信息 | 提交标题与文档标 "v0.2.0"，但插件 metadata `Version` 仍为 "0.1.0"。 | 下一次发版时同步 bump 或统一版本口径。 |
| N2 | `plugin/adapter/image_message.go:56` + `imagePartSrc`（134-159） | strip 模式下仍对每个 imageRef 调用 `imagePartSrc` 计算 src，而 src 仅 describe 模式使用，属无谓开销（对 base64 大图还会做字符串拼接）。 | 在 strip 分支跳过 src 计算，或改为 describe 时惰性提取。 |
| N3 | `plugin/adapter/image_message.go:224-243`（responses 遍历） | 未处理 `computer_call_output`（output 为截图）与 `input_file`/`easy_input_file`（file_id 引用图像文件）。当前 SDK 翻译器不产出这些形态，无实害。 | 记录备忘；下期 describe 或新增格式时评估是否覆盖。 |
| N4 | `plugin/adapter/image_message.go:23-35`（`Applies`） | 不按 to_format 过滤，对 gemini 等未支持格式也 Applies（`collectImageParts` 返回 nil，Apply 变 no-op）。行为无害，但计数上这些请求记 skip 而非 idle，`/adapter/apply-count` 语义略含糊。 | 可选：`Applies` 限定三种已知 to_format，与计数语义对齐（注意与 plan"不按 format 过滤"的取舍）。 |
| N5 | `plugin/adapter/image_message_test.go:130`（ResponsesToolResult fixture） | `function_call_output.output` 用数组形态，而 OpenAI Responses 官方 spec 中 `function_call_output.output` 为 string；`custom_tool_call_output.output` 才为数组。代码对 string/array 均安全，但 fixture 略非典。 | 可补一条 `function_call_output.output` 为 string 的用例，确认 string 输出不误伤、不报错。 |

## 准入结论

**结论**：`条件准入`

**说明**：无阻塞问题，核心功能（三种格式图像 strip、幂等、gating）正确且与 host 契约兼容，可进入合并/交付；但建议在合并前或紧接的迭代处理 S1（claude `document` 块被误判为图像并打上误导性占位）并补 S2 回归测试，避免为下期 describe 埋下错误路由隐患。
