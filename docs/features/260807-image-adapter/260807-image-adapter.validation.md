# 260807 image_message adapter 用户验证

## 验证说明

- 验证对象：image_message adapter（本期仅 strip 模式）——把不支持视觉的上游模型请求中的图像 part 替换为占位文本，避免图像漏到纯文本模型导致 400 硬失败。
- 环境/前置条件：
  - CLIProxyAPI host 已加载 `bin/cpa-adapter.dll`（本期构建产物）。
  - 配置 `image_message.enabled: true`、`models: ["deepseek*"]`、`exclude_models: ["gpt-*","claude-*","gemini-*"]`。
  - 自动化单测已覆盖三种格式的识别/替换、幂等、gating、claude tool_result 嵌套、claude document 不误 strip、多图多位置替换、string tool output 不误伤（`go test ./... -race` 41 passed）。以下仅列出必须实机确认的核心场景。

> 工作流备注：按 leader 授权，跳过真实 human validation，仅汇总验证文档；待用户回电脑后可按下表补验。

## 验证项

| 验证步骤 | 预期结果 | 实际结果 | 状态 | 备注/证据 |
| -------- | -------- | -------- | ---- | --------- |
| 用带一张图片的请求（含 `image_url`/`input_image`/`image` part）走 DeepSeek（`deepseek-*`）上游，观察请求是否 400 | 请求不再因图像而 400；图像 part 被替换为占位文本 `[image omitted: model does not support vision]`，对话正常进行 | | 待验证 | 三种协议（openai / openai-response / claude）各验一次 |
| 工具输出为截图（claude 协议 `tool_result.content` 嵌套 image / responses `function_call_output.output[]` 图像） | 嵌套图像同样被替换为占位，不触发上游 400 | | 待验证 | |
| 同一请求二次命中 image_message（幂等） | 已是占位的 part 不重复处理，body 稳定 | | 待验证 | 单测已覆盖 |
| `exclude_models` 命中的模型（如 `gpt-5`）带图请求 | 图像原样透传，不做替换 | | 待验证 | 防误伤视觉原生模型 |
| 配置 `placeholder: ""` | 使用默认占位文本 | | 待验证 | 单测已覆盖 |
| claude 协议带 PDF document 块（`type:"document"` + `source.base64`）的请求 | document 块不被替换为图像占位，原样透传 | | 待验证 | 单测已覆盖（S1/S2 修复回归） |

## 验证结论

待验证（按 leader 授权跳过真实 human validation，用户回电脑后补验）。

## 待跟进

无。
