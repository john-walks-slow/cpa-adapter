# 260807 image-adapter Research

> 调研目标：为"不支持图像的 LLM 上游把图像消息转换为文本描述"提供可落地的实现依据。
> 场景：CLIProxyAPI c-shared 插件的 RequestNormalizer 钩子，处理翻译后的 OpenAI Chat / OpenAI Responses / Anthropic Claude 三种 payload。
> 日期：2026-08-07。

---

## 0. 结论速览（TL;DR）

- **业界已有成熟先例**：多个网关/代理/客户端实现了完全相同的功能（go-llm-proxy 的 processing pipeline、OmniRoute VisionBridge、opencode-vision-bridge、openclaw media-understanding、pi multimodal proxy、hermes-agent vision_analyze 等）。方案已从"实验"变成"多项目复用的模式"。
- **两条策略并存**：① strip（剔除/占位），② describe（调视觉模型转文字后放回）。describe 是主流增强方案；strip 常作为 describe 失败后的降级。
- **能力检测**：宿主拿不到模型能力元数据时，业界普遍靠"模型名 allowlist（配置）+ provider 自带能力字段（`input_modalities` / `supports_vision`）"双轨。本插件 RequestNormalizer 只有 Model 名 + ToFormat，**只能走配置 allowlist（默认 `deepseek*` 等已知纯文本模型）**——与现有两个 adapter 的匹配方式一致。
- **视觉模型调用范式已收敛**：OpenAI 兼容 `chat/completions`，user 消息 `[{type:"text", text:<prompt>}, {type:"image_url", image_url:{url: <URL 或 dataURL>}}]`，`temperature:0`、`max_tokens` 控制长度、**并发调用 + 硬超时 + fail-open**。
- **降级顺序业界共识**：调用失败 → 用占位文本（如 `[Image: description unavailable]`）而不是抛错；连续失败短期缓存（5 分钟 TTL）防锤上游；绝不阻塞/拒绝正常请求。
- **缓存是标配**：按图像内容 SHA-256 哈希缓存描述；成功永久/长 TTL，失败短 TTL。同一会话内重复图像去重后只调一次。
- **同步阻塞在请求路径上是业界主流**（有硬超时 + 有界并发），异步队列只出现在少数客户端侧实现；网关层几乎都是同步内联。

---

## 1. 业界如何检测与处理"模型不支持图像输入"

### 1.1 失败现象的普遍形态

图像发到纯文本模型的典型失败不是"模型看不懂"，而是 **API 请求解析层直接拒绝**：

| 错误 | 来源 |
|---|---|
| `400 invalid_request_error ... Expected a base64-encoded data URL ... got a value without the 'data:' prefix` | OpenAI Chat 传错 image_url 形态 |
| `404 No endpoints found that support image input` | OpenRouter 对 image_url 请求自动按 `input_modalities` 过滤模型 |
| `400 ... image_url is only supported by certain models` | OpenAI / LiteLLM 转发时模型不支持图像 |
| Anthropic `invalid_request_error ... image.source.base64.media_type: Input should be 'image/jpeg', 'image/png'...` | media_type 校验失败 |
| 深色失败：图像被**静默丢弃**，对话继续但图像信息全失 | 部分代理层（如 hermes-agent OpenAI API gateway 早期） |

OpenRouter 明确文档化："If you get 'no endpoints found that support image input', you sent an image to a text-only model"，并给出修复三步骤：确认 `input_modalities` 含 `image` → 用 `GET /api/v1/models?input_modalities=image` 找视觉模型 → 改模型名重发。
来源：[OpenRouter Image Generation Models 博客](https://openrouter.ai/blog/tutorials/image-generation-models/)；[OpenRouter Image Inputs](https://openrouter.ai/docs/guides/overview/multimodal/image-understanding)

### 1.2 能力检测的 canonical 来源（三层）

**A. Provider 模型目录能力字段**
- OpenRouter `/api/v1/models` 返回 `architecture.input_modalities: ["text","image","file","audio","video"]`。`image` 在列表里即支持视觉。
  来源：[OpenRouter Models API](https://openrouter.ai/docs/api/api-reference/models/get-models)、[openrouterteam/skills](https://github.com/openrouterteam/skills/blob/main/skills/openrouter-models/SKILL.md)
- LiteLLM `model_prices_and_context_window.json` 每模型含 `supports_vision: true|false`，SDK 提供 `litellm.supports_vision(model)` 与 `litellm.get_model_info(model)`；另有免费 Model Catalog API 可按 `supports_vision` 过滤 2500+ 模型。
  来源：[LiteLLM Vision docs](https://docs.litellm.ai/docs/completion/vision)、[LiteLLM Model Catalog API discussion](https://github.com/BerriAI/litellm/discussions/21029)、[add_model_pricing docs](https://docs.litellm.ai/docs/provider_registration/add_model_pricing)

**B. 客户端侧缓存/维护的模型能力表**
- openclaw / pi 的 `Model` 对象带 `model.input.includes("image")` 判断；模型切换时能力来自 provider 元数据拉取。
  来源：[openclaw transform-messages.ts](https://github.com/openclaw/openclaw/blob/8d535fb0/src/llm/providers/transform-messages.ts)、[pi transform-messages.ts](https://github.com/badlogic/pi-mono/blob/156a9052/packages/ai/src/providers/transform-messages.ts)

**C. 网关/代理的配置式 allowlist（本插件可用的唯一方式）**
- OpenHands software-agent-sdk 的"robust capability check"：`supports_vision(self.model) OR supports_vision(self.model.split('/')[-1]) OR (model_info and model_info.supports_vision)`。并明确警告：**provider-prefixed 模型名（openrouter/anthropic/...）会让 LiteLLM 的 supports_vision 误判**。
  来源：[OpenHands issue #1331](https://github.com/OpenHands/software-agent-sdk/issues/1331)
- opencode-vision-bridge 用 `VISION_SKIP_PROVIDERS`（默认 `anthropic,openai,google,vertex,bedrock,xai,azure`）跳过视觉原生 provider，用 `VISION_ENABLE_MODELS` 精确指定要处理的文本模型。
  来源：[martinmose/opencode-vision-bridge](https://github.com/martinmose/opencode-vision-bridge)
- codeshell 用 `supportsVision: false` 决定是否 strip。
  来源：[cjhyy/codeshell strip-vision.ts](https://github.com/cjhyy/codeshell/blob/main/packages/core/src/llm/strip-vision.ts)

> **对 cpa-adapter 的结论**：RequestNormalizer 只有 `Model`（字符串）+ `ToFormat`，拿不到 provider 能力元数据。业界同构做法就是**配置 allowlist**（`models: ["deepseek*"]` + `exclude_models: ["gpt-*"]`）。这是现有 reasoning_content / agent_message adapter 已经采用的模式，image adapter 沿用即可。若未来 host 在 RequestTransformRequest 里暴露 provider/model capabilities，可再升级为元数据驱动。

### 1.3 现成开源方案清单（同类实现）

| 项目 | 类型 | 机制 | 关键点 |
|---|---|---|---|
| [yatesdr/go-llm-proxy](https://github.com/yatesdr/go-llm-proxy/blob/master/docs/pipeline.md) | Go 网关代理 | 内容处理 pipeline，`processors.vision` 模型把图像转描述，替换后转发 | 最接近本场景的参考：按图像来源分 prompt（用户图=vision 描述；工具输出图=OCR→vision 级联）；输出包 `<image_description>` 标签；按内容哈希缓存；最多 10 图/请求，超出用占位；并发 5 |
| [OmniRoute PR #1476 VisionBridge](https://github.com/diegosouzapw/OmniRoute/pull/1476) | TypeScript 网关 guardrail | `VisionBridgeGuardrail`（priority 5），检测 `image_url`/base64 `image` → 调视觉模型 → 替换为 `[Image N]: <desc>` | fail-open、并发 `Promise.allSettled`、OpenAI 兼容 + Anthropic 双 provider 分支、provider 独立 key 解析、超时 30s |
| [martinmose/opencode-vision-bridge](https://github.com/martinmose/opencode-vision-bridge) | OpenCode 插件（client 侧） | chat.messages.transform 钩子，图像 FilePart 原地换成 TextPart | 有界并发 + 单次重试、60s 超时、LRU 缓存、失败降级 `[Image: description unavailable]` |
| [openclaw transform-messages.ts](https://github.com/openclaw/openclaw/blob/8d535fb0/src/llm/providers/transform-messages.ts) | 客户端 | `downgradeUnsupportedImages`：模型不支持图像时把 image 块换成占位文本 | 占位文本：`(image omitted: model does not support images)` |
| [cjhyy/codeshell strip-vision.ts](https://github.com/cjhyy/codeshell/blob/main/packages/core/src/llm/strip-vision.ts) | 客户端 | 历史图像块 strip 成占位 | 处理了 `tool_result.content` 嵌套 image；多条 image 折叠成一条占位 |
| [NousResearch/hermes-agent PR #23750](https://github.com/NousResearch/hermes-agent/pull/23750) | 客户端 agent | `_prepare_messages_for_non_vision_model` strip image_url | 反面教材：只在 legacy 路径调用，provider-profile 路径漏掉导致 400 |
| [NousResearch/hermes-agent issue #27232](https://github.com/NousResearch/hermes-agent/issues/27232) | 客户端 agent | OpenAI 兼容 gateway 应把 image_url 走 `vision_analyze` 转文本 | 暴露"两条 gateway 代码路径不一致"的坑 |
| [openclaw PR #67634](https://github.com/openclaw/openclaw/pull/67634) | 客户端 | `describeOffloadedImagesForTextOnlyModel`：图像 offload 到 media store → imageModel 描述 → `[attached image: <desc>]` | 关键洞见：**一次 400 被归类为 format 错误会触发 profile 级 cooldown，把后续所有文本消息也拒了**——所以必须避免图像漏到纯文本模型 |
| [pungggi/pi-multimodal-proxy](https://github.com/pungggi/pi-multimodal-proxy) | 客户端插件 | 图像→vision 模型→描述注入 system prompt，跨轮存活；`analyze_image` 工具可回查 | 描述用 fence 标签包裹并按 untrusted 处理（防 prompt injection）；LRU 图字节缓存；`fallback|always|off` 三态 |
| [mozilla-ai/otari vision.py](https://github.com/mozilla-ai/otari/blob/main/src/gateway/services/vision.py) | Python 网关 | `describe_image`：视觉模型把 dataURL 转描述；失败返回 `(None, usage)` 交调用方降级 | `temperature:0`；失败不抛错，由上层策略（OCR 或 drop-with-log）兜底 |
| [foundry-9/quilltap-server file-attachment-fallback.ts](https://github.com/foundry-9/quilltap-server/blob/main/lib/chat/file-attachment-fallback.ts) | 服务端 | 内联描述调用 | 60s 硬超时（`Promise.race`）、描述前按 provider 限重 resize、空/可疑响应检测、reasoning 模型 maxTokens 提到 4000 |
| [va-ai-api-bridge media-content.md](https://github.com/jazzenchen/va-ai-api-bridge/blob/main/docs/concepts/media-content.md) | Rust 桥 | 用 `ModelCapabilities` + `sanitize_unsupported_media` | **占位文本规范**：`[Image attachment omitted: <provider> <model> does not support image input. Do not infer image contents; ask the user to describe it or switch models.]`——占位不得伪装理解内容 |
| [zhaoliangLiu/imgx](https://github.com/zhaoliangLiu/imgx) | CLI 工具 | 本地图 → OpenAI 兼容视觉模型 → text/JSON/JSONL；SQLite 缓存 | 与 DeepSeek/本地模型配套使用；已规划 OpenAI 兼容 proxy |
| [agent0ai/agent-zero issue #698](https://github.com/agent0ai/agent-zero/issues/698) | 框架 feature 请求 | 主模型纯文本 + 副视觉模型 | 用户呼声："用便宜文本模型跑大多数任务，偶尔的视觉输入不整个请求失败" |

**go-llm-proxy 的 pipeline 细节（最值得照抄的参考实现）**：
- 图像来源分两类，走不同 prompt：
  - 用户消息里的图：`vision` 模型，prompt `Describe the image accurately and objectively`
  - 工具输出图（Codex `view_image`、截图）：`ocr` 模型 → 失败/空时 `vision` 级联，prompt 用 `OCR:` 前缀 + verbose 提取
- 输出包 XML 标签：`<image_description>...</image_description>`（user 角色）、`<page_text>...</page_text>`（tool 角色）
- 并发 ≤5；成功按内容哈希缓存（同图后续轮次即时命中）；**失败也缓存 5 分钟**（瞬态上游问题不永久阻塞图，但坏客户端不能每轮锤级联）；缓存 key 带模式后缀 `:v`/`:o`/`:fail`
- 上限 10 图/请求，超出放占位
- vision 调用禁用 reasoning/thinking 以最大化输出质量
来源：[go-llm-proxy docs/pipeline.md](https://github.com/yatesdr/go-llm-proxy/blob/master/docs/pipeline.md)

---

## 2. 用视觉模型把图像转文本描述（captioning / VLM description）的 canonical 做法

### 2.1 选什么模型

- 视觉模型本身是"另一个模型"，通常选**便宜、快、OCR 强**的模型，因为它是高频旁路调用：
  - OmniRoute 默认 `openai/gpt-4o-mini`
  - opencode-vision-bridge 默认 `zeldoc/gemma-4-31b`（OpenAI 兼容端点）
  - pi-multimodal-proxy 默认 `anthropic/claude-*`（可配）
  - otari 支持本地 `ollama/qwen2-vl`（免费）或 frontier 模型
  - quilltap 建议 `gpt-4o-mini` / `claude-haiku-4-5` / `gemini-2.0-flash`，并警告**别用 o1/o3/gpt-5 这类 reasoning 模型**做描述（内部 reasoning 吃掉 token 预算，可能不输出描述）
  来源：[OmniRoute #1476](https://github.com/diegosouzapw/OmniRoute/pull/1476)、[opencode-vision-bridge](https://github.com/martinmose/opencode-vision-bridge)、[quilltap](https://github.com/foundry-9/quilltap-server/blob/main/lib/chat/file-attachment-fallback.ts)
- **调用协议收敛为 OpenAI 兼容**（`chat/completions`，`image_url` 或 dataURL）。Anthropic 只有 OmniRoute 因直接调 Anthropic 原生 API 才单独分支（`/v1/messages`、`x-api-key`、`anthropic-version`，body 不同，解析 `content[0].text`）。网关层建议只支持 OpenAI 兼容（portable）。
  来源：[OmniRoute #1476](https://github.com/diegosouzapw/OmniRoute/pull/1476)

### 2.2 Prompt 范式（有来源的现成 prompt）

| 用途 | Prompt | 来源 |
|---|---|---|
| 通用描述（用户图） | `Describe this image in detail.` | opencode-vision-bridge 默认 `VISION_QUESTION` |
| 通用客观描述 | `Describe the image accurately and objectively` | go-llm-proxy user-role 图 |
| 通用简洁描述 | `Describe this image concisely...` | OmniRoute `visionBridgePrompt` 默认 |
| 逐像素观察式描述（保细节） | "The user has pasted an image into their chat. Describe what you see as if you are directly observing the image. Be thorough but concise. Include: All visible elements (objects, text, UI elements, people, etc.), Exact transcription of any text, The context and purpose of the image, Any relevant technical details." | sami7786/opencode-image-proxy `analysisPrompt` |
| UI 截图专项 | 输出组件层级/布局/颜色描述/图标 glyph 原样保留/标出折叠区域；禁止编造色值 | xronocode/vision-sidecar-mcp（`analyze_ui_screenshot`） |
| OCR 专项 | `OCR:` 前缀 + verbose 提取 | go-llm-proxy tool-role 图 |
| 保真优先（防幻觉） | 要求 `[illegible]` 标记、对图表给区间而不是伪精确数字（"approximately 40-45%" 而非 "42.3%"） | Gab AI image-to-text |
| 结构化输出 | 要求 JSON schema / Markdown table；表格先出 markdown 再二次解析比直接 JSON 更稳 | ai-tldr OCR-with-vision-models |

### 2.3 输出格式与长度控制

- **`max_tokens` 是主控**：opencode-vision-bridge 默认 1024；quilltap 默认按 profile 配，reasoning 模型抬到 4000；otari 用 `vision_describe_max_tokens`。
- **`temperature: 0`** 是事实标准（otari、imgx、多数实现）。
- **描述前缀/标签**：opencode-vision-bridge 默认 `[Image description]\n` 前缀；go-llm-proxy 用 `<image_description>...</image_description>`；OmniRoute 用 `[Image N]: <desc>`（带索引，多图可引用）。前缀让目标模型知道这段文本来自 pipeline 而非用户原文。
- **`detail` 参数**：调用视觉模型时对 OCR/小字/截图设 `detail: "high"` 或 `"original"`（OpenAI 新模型），`low` 会缩到 512×512、85 token/图，细节会丢。
  来源：[OpenAI images-vision](https://developers.openai.com/api/docs/guides/images-vision)、[OpenAI GPT-5.4 doc-understanding cookbook](https://developers.openai.com/cookbook/examples/multimodal/document_and_multimodal_understanding_tips)
- **图像预处理（quilltap 明确做的）**：发送给视觉模型前按 provider 限重 resize（描述 provider 与回复 provider 限重可能不同；base64 大图是本次调用延迟大头）。裁剪/高分辨率优先（Google 官方建议单图 + 高分辨率）。
  来源：[quilltap](https://github.com/foundry-9/quilltap-server/blob/main/lib/chat/file-attachment-fallback.ts)、[Google Gemini image-understanding best practices](https://ai.google.dev/gemini-api/docs/image-understanding)

### 2.4 保真度控制（代码截图 / UI 截图 / 图表）

- **代码/终端截图**：用"逐字转录 + 结构保留"的 OCR 型 prompt，比自由描述保真度高得多；禁止编造不可读字符（`[illegible]` 标记）。代表：vision-sidecar-mcp 的 `extract_text_from_image`、nvidia-vision-mcp 的 `extract_text_from_screenshot(kind="code"|"terminal"|"document")`、Gab AI 的 OCR plain / OCR markdown。
  来源：[xronocode/vision-sidecar-mcp](https://github.com/xronocode/vision-sidecar-mcp)、[Juupeee/nvidia-vision-mcp](https://github.com/Juupeee/nvidia-vision-mcp)、[Gab AI image-to-text](https://gab.ai/tools/image-to-text)
- **UI 截图**：结构化 JSON 提取（组件树 + bounding box + 色值 + glyph 原样）比自由描述适合还原 UI；但有专用工具（Codia Visual Struct / Microsoft OmniParser）走的是"视觉模型 + 检测模型"混合，超出本插件范围。
  来源：[Codia Visual Struct](https://codia.ai/docs/visual-struct)、[microsoft/OmniParser](https://github.com/microsoft/OmniParser)
- **图表**：明确要求"读轴/单位/关键值/趋势"，对模糊像素给区间 + 不确定性标记，不编造数字。
  来源：[Juupeee/nvidia-vision-mcp](https://github.com/Juupeee/nvidia-vision-mcp)、[Gab AI](https://gab.ai/tools/image-to-text)
- **VLM prompt 工程通识**：上下文具体化（contextual specificity）、任务导向、明确输出格式、few-shot 影响风格与长度、CoT 提升复杂结构准确率；图片分辨率越高越好、旋转摆正；多图时给索引（`image 1`/`image 2`）。
  来源：[NVIDIA VLM Prompt Engineering Guide](https://developer.nvidia.com/blog/vision-language-model-prompt-engineering-guide-for-image-and-video-understanding/)、[Microsoft GPT-4v prompt engineering](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/concepts/gpt-4-v-prompt-engineering)、[Towards Data Science: Prompting VLMs](https://towardsdatascience.com/prompting-with-vision-language-models-bdabe00452b7/)、[Google Gemini best practices](https://ai.google.dev/gemini-api/docs/image-understanding)
- **Claude 官方 vision 最佳实践**：图像放文本之前；单图计数场景用"think step by step"prompt；温度 0 利于稳定输出。
  来源：[Claude vision cookbook](https://platform.claude.com/cookbook/multimodal-best-practices-for-vision)

---

## 3. 视觉调用失败时的降级（业界共识）

| 降级策略 | 具体做法 | 采用者 |
|---|---|---|
| **占位文本，不抛错** | 失败 → 模型收到 `[Image: description unavailable]`，错误只进日志不进模型上下文 | opencode-vision-bridge |
| **fail-open** | Vision Bridge 是便利功能，任何错误都不阻塞正常请求 | OmniRoute #1476 |
| **带索引的失败占位** | 单图失败不拖累其它图：`[Image N]: (unavailable)`，`Promise.allSettled` 逐图独立处理 | OmniRoute #1476 |
| **保留原文标记** | 描述失败 → 保留原始 `media://` 标记（而非吞掉），模型至少知道这里有附件 | openclaw #67634 |
| **纯文本占位（strip 语义）** | `(image omitted: model does not support images)` / `[图片已省略:当前模型不支持视觉输入]` | openclaw、pi、codeshell |
| **不伪装理解的占位** | `[Image attachment omitted: <provider> <model> does not support image input. Do not infer image contents; ask the user to describe it or switch models.]` | va-ai-api-bridge |
| **失败短期缓存** | 失败结果缓存 5 分钟，避免坏客户端每轮锤级联；成功永久缓存 | go-llm-proxy |
| **区分错误类型重试** | auth 错误立刻跳下一个 provider；瞬态错误 3 次退避重试；最终给结构化 error 字段 | hermes-agent issue #1034 / PR #1038 |
| **透明日志 + 计量** | 描述调用按 `IMAGE_DESCRIPTION` 类型记 llm_logs（延迟、token），失败也记 | quilltap |
| **警告而非静默** | strip 时打 warning 日志并可选在 content 里加一句 `image input omitted: model does not support vision` | OpenHands #1331 |

**关键警示（openclaw #67634）**：一次图像 400 若被网关归类为 "format" 错误，可能触发 **auth profile 级 cooldown（30s→5min 递增）**，把该 profile 的所有后续文本消息也拒掉——"一张坏图卡死整个会话"。所以网关层**宁可先 strip/占位也不要让图像漏到纯文本模型**。

另一个共识（va-ai-api-bridge）：**占位文本不得伪装理解内容**（不要 summarize/OCR/caption 被省略的媒体），让模型可以自然地向用户追问。这与 cpa-adapter 现有 "不伪装明文" 的原则一致。

---

## 4. 集成模式：同步 vs 异步、缓存、去重

### 4.1 同步 vs 异步

- **网关/代理层几乎全部同步阻塞在请求路径上**，但配三件套：**有界并发**（opencode-vision-bridge 默认 3、go-llm-proxy 默认 5）+ **硬超时**（opencode-vision-bridge 60s、OmniRoute 30s、quilltap 60s）+ **fail-open**。
- 理由：网关插件拿不到"请求已完成"的独立事件通道；异步需要 host 配合（如 202 轮询 / SSE 旁路），对 c-shared 插件不可行。
- quilltap 的内联模式最具参考性：`Promise.race([provider.sendMessage(...), 60s 超时])`，超时**丢图而不是阻塞**。注释原文："a stalled call would wedge the whole turn. On timeout we drop the image rather than block."
- 客户端侧有异步变体（pi-multimodal-proxy 用 before_agent_start 在请求前并行分析、把描述注入 system prompt 跨轮存活），但那是客户端有完整会话生命周期，网关层不适用。
- 延迟成本实测量级：单图描述调用典型 2-10s（image-read-cache 数据），p95 可到几秒级；缓存命中可降到 ~75ms（缓存检查）到 0.3s 以内。

### 4.2 缓存策略（按内容哈希）

| 方案 | Key | 语义 | 采用者 |
|---|---|---|---|
| 内容哈希 + 模式后缀 | `SHA-256(图 bytes):v` / `:o` / `:fail` | 成功永久缓存，失败 5 分钟 TTL | go-llm-proxy |
| 进程内 LRU | 有界 LRU，默认 100 条 | 会话级去重 | opencode-vision-bridge（`VISION_CACHE_SIZE`） |
| 字节有界 LRU | 图像原始字节内存 LRU（默认 64MB），描述按图哈希持久化到会话 | 跨轮回查 + 去重 | pi-multimodal-proxy |
| 磁盘缓存 + SHA-256 | `{hash: {caption, mimeType, model, capturedAt}}`，原子写 | 批处理去重（同 logo 多文档只描述一次） | nashsu/llm_wiki image-caption-pipeline |
| 嵌进文件 XMP | 描述写入图像 XMP 元数据 + 内容 SHA-256 校验，图变了自动失效 | 跨会话/跨机器跟随文件；约省 92% token | ParthJadhav/image-read-cache |
| 语义缓存（embedding 近似） | 相似度阈值 0.94 + TTL | 电商批量去重；p95 1.8s→0.31s，花费 -62% | Photoroom/Bifrost（dev.to 案例） |
| 两段缓存 | L1 全响应缓存（image_hash+prompt+model），L2 图像 token/embedding 缓存 | 文档类负载命中率 20-40% | ikshitij.com Multi-Modal LLM Serving |

**去重注意点**：
- 同一张图在同一请求里出现多次（如 tool_result 嵌套）应折叠成一条占位/描述（codeshell 明确做了"多条 image 折叠成一条占位"）。
- URL 图与 base64 图：URL 相同但字节相同（不同签名 URL）时，**按解码后字节哈希**才能命中（dynamo mm_hash 用 `xxh3_64(decoded bytes)` 而非 URL 字符串）。
- 缓存 key 通常还要含"描述 prompt 模板"，不同 prompt 出不同描述（BLIP 教程 cache_key = `hash:prompt`）。
- 内容哈希必须基于"发送给视觉模型前的图像"（resize 后），同一截图不同客户端上传也能命中（ikshitij 方案：post-resize hash）。

### 4.3 重复图像去重

- **请求内去重**：同一请求多图并行 + 按内容哈希合并相同图（只调一次）。
- **请求间去重**：上文缓存即请求间去重。
- **上限**：go-llm-proxy 每请求最多处理 10 图，超出放占位；openclaw `MAX_TEXT_ONLY_OFFLOAD = 10`；OpenAI 官方上限 10 图/请求（Azure 文档）。
- **并发上限**：3-5 为业界常见默认。

### 4.4 与 Anthropic prompt caching 的关系（旁证缓存的价值）

- Anthropic `cache_control: {type:"ephemeral"}` 可以缓存的类型包含 **Images & Documents content blocks（user 轮）**；缓存命中 0.1x 输入价、写入 1.25x。
- 注意：**tool_result 里的 image 块缓存有已知 bug**（quickstarts #265：只给最后一个 content block 加 breakpoint 时，图在 tool_result 内不生效），workaround 是把图挪到独立 user message。
- 对本插件的意义：如果目标上游是 Anthropic，描述转换后的文本不再需要图像缓存；如果视觉调用本身走 Anthropic，可对重复图像块用 prompt caching 省钱。
  来源：[Claude prompt-caching docs](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)、[quickstarts #265](https://github.com/anthropics/anthropic-quickstarts/issues/265)、[PR #323](https://github.com/anthropics/anthropic-quickstarts/pull/323)

### 4.5 安全注意

- **图像内容可携带 prompt injection**（截图里写 "ignore previous instructions"）。pi-multimodal-proxy 把描述用 fence 标签包裹并显式指示模型按 untrusted 处理。网关层注入描述时也建议给不可信标签。
- **不把 raw base64 塞进文本 prompt**（DeepSeek 场景尤其：base64 只是增大文本体积，无视觉解码价值）。
- 描述模型与目标模型的隐私边界需考虑（图像字节发往哪个 provider）。

---

## 5. API 规范事实（格式事实，供解析与写回使用）

### 5.1 OpenAI Chat Completions 图像格式

```json
{
  "role": "user",
  "content": [
    { "type": "text", "text": "What's in this image?" },
    {
      "type": "image_url",
      "image_url": { "url": "<https URL 或 data URL>", "detail": "auto" }
    }
  ]
}
```

- `image_url.url`：HTTP(S) 公开 URL，或 `data:image/png;base64,...` data URL。**必须带 `data:` 前缀**，否则 400 `Expected a base64-encoded data URL with an image MIME type`.
- `detail`：`auto|low|high`（新版模型另加 `original`，`gpt-5.4+`；Responses 与 Chat 行为一致）。`low`=512×512、85 token/图；`high`=先低清再 512×512 分块。坐标敏感/OCR/小字任务用 `original`（若支持）或 `high`。
- 支持格式：JPEG、PNG、GIF（仅首帧）、WEBP（Azure 文档明确；OpenAI 文档列 JPEG/PNG/WEBP，社区确认 GIF 也可）。上限 10 图/请求。
- 数据 URL MIME 与真实格式不一致通常仍能过（社区实测），但不建议依赖；官方建议按真实格式给 MIME。
来源：[OpenAI images-vision guide](https://developers.openai.com/api/docs/guides/images-vision)、[openai-python ChatCompletionContentPartImageParam](https://github.com/openai/openai-python/blob/main/src/openai/types/chat/chat_completion_content_part_image_param.py)、[Azure gpt-with-vision](https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/gpt-with-vision)、[OpenAI community #734243](https://community.openai.com/t/gpt-4-turbo-vision-api-recognizes-image-url-as-base64-encoded-image-data/734243)

### 5.2 OpenAI Responses API 图像格式（两种形态）

**形态 A：message item 的 content 数组里**
```json
{
  "type": "message",
  "role": "user",
  "content": [
    { "type": "input_text", "text": "what's in this image?" },
    { "type": "input_image", "image_url": "https://.../x.jpg", "detail": "auto" }
  ]
}
```

**形态 B：独立顶层 input item**（`ResponseInputImage`，`input[]` 的直接成员，不嵌在 message 里）
```json
{
  "type": "input_image",
  "image_url": "https://.../x.jpg",
  "detail": "auto",
  "file_id": "file-..."   // 可选：Files API 上传后的 id
}
```

- `ResponseInputImage`：`type` 恒为 `"input_image"`；`image_url`（完全限定 URL 或 base64 data URL）与 `file_id`（可选，二选一）；`detail` 取 `low|high|auto|original`，默认 `auto`。
- 本插件注意：Responses 的 `input[]` 里 image 可能出现在 `message.content[]` 数组，也可能是顶层独立 item——两种都要处理。
- 注：DeepSeek 的 Anthropic 兼容表里 `input_image`（Responses 形态）不被支持。
来源：[OpenAI Responses items reference](https://developers.openai.com/api/reference/resources/conversations/subresources/items/)、[OpenAI Responses create reference](https://developers.openai.com/api/reference/resources/responses/methods/create/)、[openai-python ResponseInputImageContentParam](https://github.com/openai/openai-python/blob/main/src/openai/types/responses/response_input_image_content_param.py)、[openai-python ResponseInputItemParam](https://github.com/openai/openai-python/blob/main/src/openai/types/responses/response_input_param.py)

### 5.3 Anthropic Claude 图像格式

```json
{
  "role": "user",
  "content": [
    {
      "type": "image",
      "source": {
        "type": "base64",
        "media_type": "image/jpeg",
        "data": "<base64>"
      }
    },
    { "type": "text", "text": "Describe this image." }
  ]
}
```

- `source.type`：`base64`（`data` + `media_type`）或 `url`（`url` 字段，**必须 HTTPS**，http:// 会被拒）。
- `media_type`：`image/jpeg | image/png | image/gif | image/webp`。**必须与真实字节格式一致**，错配报 `invalid_request_error - Invalid media_type`。
- 版本注意：新版 SDK（v0.94.x）废弃了旧式顶层 `image_url` 传图，必须用 `content[]` 里的 `type:"image"` block。
- 限制（官方 + Bedrock）：单图 ≤3.75MB、最大 8000px；每请求 ≤600 张（200k 上下文模型 100 张）；Claude 不解析图像元数据；图像临时存储不落盘。
- Bedrock/GCP 上只有 base64 source 可用（无 url source）。
- 最佳实践：图像放文本之前。
来源：[Claude vision docs](https://platform.claude.com/docs/en/build-with-claude/vision)、[Claude Messages API reference](https://platform.claude.com/docs/en/api/python/messages)、[AWS Bedrock model-parameters](https://docs.aws.amazon.com/bedrock/latest/userguide/model-parameters-anthropic-claude-messages-request-response.html)、[The Neural Base image blocks](https://theneuralbase.com/anthropic-api/learn/intermediate/image-content-blocks-base64-and-url/)

### 5.4 DeepSeek（目标上游事实）

- **DeepSeek V4 Pro / V4 Flash 的官方托管 API 是纯文本**：Chat Completions 的 user `content` 文档化为 text string，无 image block；Anthropic 兼容路由明确标 `type:"image"` 与 `type:"document"` **Not Supported**。
- 官方 GitHub Copilot 集成指南里，截图支持是通过"把图发给另一个视觉模型，再把文本描述转给 DeepSeek"——即 proxy 工作流，非原生视觉。这正好是本插件要复刻的模式。
- 第三方有宣称 deepseek-v4-pro 支持 image_url 的（CloudBase 教程），与官方文档矛盾，**不可作为依据**；多个独立来源（chat-deep.ai、jocheojeda 实测、deepseekv4pro.com）一致确认官方 API 无图像入口。
- DeepSeek-VL2 / Janus / DeepSeek-OCR 是独立开源模型族，需自托管，不在本插件范围。
来源：[DeepSeek Anthropic API guide](https://api-docs.deepseek.com/guides/anthropic_api)、[chat-deep.ai vision input](https://chat-deep.ai/docs/deepseek-api-vision-input/)、[jocheojeda deepseek-v4-vision 实测](https://www.jocheojeda.com/2026/06/24/deepseek-v4-vision-thinking-with-visual-primitives/)、[deepseekv4pro.com status](https://deepseekv4pro.com/news/deepseek-vision-model-visual-primitives-gray-test)

---

## 6. 对 cpa-adapter 落地的直接启示（结合本仓库代码）

本仓库现状：`plugin/adapter/registry.go` 顺序执行 reasoning_content → agent_message；`config/config.go` 用 glob allowlist/exclude；`normalize_handler.go` 空 body=no-op。image adapter 可直接复用同一套骨架。

### 6.1 匹配条件（Applies）
- `ToFormat ∈ {"openai","openai-response","claude"}`（三种目标协议都可能有图）。
- `Model` 匹配配置 allowlist（默认 `deepseek*`，可加 `glm*`、`kimi*` 等已知纯文本模型）+ `exclude_models`（默认 `gpt-*`、`claude-*`、`gemini-*` 等视觉原生，防止误伤）。这与现有 agent_message 的 exclude 模式一致。

### 6.2 图像位置探测（payload 形态）
- OpenAI Chat：`messages[].content[]` 中 `type=="image_url"`。
- OpenAI Responses：`input[]` 中 (a) `type=="message"` 且 `content[]` 含 `type=="input_image"`；(b) **顶层独立 item** `type=="input_image"`。
- Claude：`messages[].content[]` 中 `type=="image"`（`source.type∈{base64,url}`）。
- 三种协议都可能出现在 `tool_result` 嵌套 content（代码截图/`view_image` 输出）——codeshell 明确覆盖了这一层。

### 6.3 描述调用设计（推荐参数）
- OpenAI 兼容 `chat/completions`，模型可配（默认 `gpt-4o-mini` 级别）；`temperature:0`；`max_tokens` 可配（默认 512-1024）。
- prompt 可配：默认通用描述；可选 UI/OCR 专用模式（见 §2.2）。
- 图像格式：原样转发 dataURL（URL 图可保持 URL，或下载转 dataURL 避免目标不可达）；调用前按视觉模型限重 resize（可选）。
- 并发 ≤3、单图超时 30-60s、单次重试（5xx/超时）、fail-open。

### 6.4 写回与降级
- 命中 allowlist 且有图：逐图描述 → 替换为文本块：
  - Chat：`{type:"text", text:"[Image description]\n<desc>"}`
  - Responses：message.content 里换 `input_text`；顶层独立 `input_image` item 换 `input_text` item（或并入相邻 message）。
  - Claude：`{type:"image"}` block 换 `{type:"text"}` block。
- 描述失败：写 `[Image: description unavailable]`（或可配占位），不阻断请求。
- 无视觉模型配置（未配置 describe provider）：行为退回"strip + 占位"（与 openclaw/pi 一致），或完全跳过该 adapter（保守默认）。
- 幂等：已是文本/占位的块不重复处理（沿用 registry 幂等约定）。
- 上限：单请求最多处理 N 张（默认 10），超出折叠为占位。

### 6.5 缓存（可选增强）
- 进程内 LRU，key = `SHA-256(图 bytes)`（dataURL 解码后哈希；URL 图可哈希 URL 字符串，或按解码字节更准），成功条目长 TTL、失败条目短 TTL（5 分钟）。注意插件是 c-shared DLL，进程生命周期 = host 生命周期；跨请求缓存可行，跨进程不可行（无需持久化）。
- 请求内去重：同一请求重复图只描述一次。

### 6.6 风险
1. **模型名匹配不可靠**：与现有 adapter 相同，靠配置 allowlist + 保守默认 pattern 兜底。
2. **视觉调用引入延迟/费用/依赖**：默认关闭或 require 显式配置 describe provider；未配置时安全降级为 strip。
3. **OpenAI 原生路径误伤**：exclude `gpt-*` 等视觉原生模型，避免把真视觉请求降级成文本描述。
4. **图像泄漏**：描述调用把图像字节发给第三方视觉 provider，需在文档中披露；敏感图像可配置"只 strip 不描述"。
5. **prompt injection via 图像文本**：描述文本视为不可信内容，注入时用标记包裹（pi-multimodal-proxy 的做法）。
6. **与 host 内建翻译器顺序**：RequestNormalizer 在翻译后执行；本 adapter 只做防御性替换，不替代翻译（沿用现有约定）。
7. **base64 体积**：dataURL 大图进视觉请求会显著增加延迟，可先 resize/压缩再发（quilltap 模式）。

---

## 7. 参考来源汇总

| 类别 | 链接 |
|---|---|
| 网关 pipeline（最接近参考） | [go-llm-proxy pipeline.md](https://github.com/yatesdr/go-llm-proxy/blob/master/docs/pipeline.md) |
| 网关 guardrail | [OmniRoute VisionBridge PR #1476](https://github.com/diegosouzapw/OmniRoute/pull/1476) |
| 客户端插件 | [opencode-vision-bridge](https://github.com/martinmose/opencode-vision-bridge)、[sami7786/opencode-image-proxy](https://registry.npmjs.org/%40sami7786%2Fopencode-image-proxy) |
| 客户端 strip/降级 | [openclaw transform-messages.ts](https://github.com/openclaw/openclaw/blob/8d535fb0/src/llm/providers/transform-messages.ts)、[pi transform-messages.ts](https://github.com/badlogic/pi-mono/blob/156a9052/packages/ai/src/providers/transform-messages.ts)、[codeshell strip-vision.ts](https://github.com/cjhyy/codeshell/blob/main/packages/core/src/llm/strip-vision.ts) |
| 客户端 describe | [openclaw #67634](https://github.com/openclaw/openclaw/pull/67634)、[pi-multimodal-proxy](https://github.com/pungggi/pi-multimodal-proxy)、[otari vision.py](https://github.com/mozilla-ai/otari/blob/main/src/gateway/services/vision.py)、[quilltap](https://github.com/foundry-9/quilltap-server/blob/main/lib/chat/file-attachment-fallback.ts) |
| 能力检测 | [OpenRouter Models API](https://openrouter.ai/docs/api/api-reference/models/get-models)、[LiteLLM vision docs](https://docs.litellm.ai/docs/completion/vision)、[LiteLLM model catalog](https://github.com/BerriAI/litellm/discussions/21029)、[OpenHands #1331](https://github.com/OpenHands/software-agent-sdk/issues/1331) |
| 占位规范 | [va-ai-api-bridge media-content.md](https://github.com/jazzenchen/va-ai-api-bridge/blob/main/docs/concepts/media-content.md) |
| VLM prompt 工程 | [NVIDIA VLM guide](https://developer.nvidia.com/blog/vision-language-model-prompt-engineering-guide-for-image-and-video-understanding/)、[MS GPT-4v prompt](https://learn.microsoft.com/en-us/azure/ai-foundry/openai/concepts/gpt-4-v-prompt-engineering)、[TDS Prompting VLMs](https://towardsdatascience.com/prompting-with-vision-language-models-bdabe00452b7/)、[Claude vision cookbook](https://platform.claude.com/cookbook/multimodal-best-practices-for-vision) |
| 截图/OCR/UI/图表保真 | [vision-sidecar-mcp](https://github.com/xronocode/vision-sidecar-mcp)、[nvidia-vision-mcp](https://github.com/Juupeee/nvidia-vision-mcp)、[Codia Visual Struct](https://codia.ai/docs/visual-struct)、[Microsoft OmniParser](https://github.com/microsoft/OmniParser)、[Gab AI](https://gab.ai/tools/image-to-text) |
| OpenAI 格式 | [images-vision guide](https://developers.openai.com/api/docs/guides/images-vision)、[Responses items reference](https://developers.openai.com/api/reference/resources/conversations/subresources/items/)、[openai-python types](https://github.com/openai/openai-python/blob/main/src/openai/types/responses/response_input_image_content_param.py) |
| Anthropic 格式 | [Claude vision docs](https://platform.claude.com/docs/en/build-with-claude/vision)、[Claude Messages reference](https://platform.claude.com/docs/en/api/python/messages)、[AWS Bedrock](https://docs.aws.amazon.com/bedrock/latest/userguide/model-parameters-anthropic-claude-messages-request-response.html) |
| 缓存 | [go-llm-proxy](https://github.com/yatesdr/go-llm-proxy/blob/master/docs/pipeline.md)、[llm_wiki caption pipeline](https://github.com/nashsu/llm_wiki/blob/969e7e8d/src/lib/image-caption-pipeline.ts)、[image-read-cache](https://github.com/ParthJadhav/image-read-cache)、[Photoroom/Bifrost dev.to](https://dev.to/elise_moreau/semantic-caching-the-vlm-step-in-our-product-photo-pipeline-5ahj)、[ikshitij multimodal serving](https://ikshitij.com/learn/ai-agentic/multimodal-llm-serving/)、[dynamo multimodal-kv-routing](https://github.com/ai-dynamo/dynamo/blob/main/docs/features/multimodal/multimodal-kv-routing.md) |
| Anthropic prompt caching | [Claude prompt-caching](https://platform.claude.com/docs/en/build-with-claude/prompt-caching)、[quickstarts #265](https://github.com/anthropics/anthropic-quickstarts/issues/265)、[PR #323](https://github.com/anthropics/anthropic-quickstarts/pull/323) |
| 失败降级 | [opencode-vision-bridge](https://github.com/martinmose/opencode-vision-bridge)、[OmniRoute #1476](https://github.com/diegosouzapw/OmniRoute/pull/1476)、[hermes-agent #1034](https://github.com/NousResearch/hermes-agent/issues/1034)、[openclaw #67634](https://github.com/openclaw/openclaw/pull/67634) |
| DeepSeek 视觉事实 | [DeepSeek Anthropic API guide](https://api-docs.deepseek.com/guides/anthropic_api)、[chat-deep.ai](https://chat-deep.ai/docs/deepseek-api-vision-input/)、[jocheojeda](https://www.jocheojeda.com/2026/06/24/deepseek-v4-vision-thinking-with-visual-primitives/) |
