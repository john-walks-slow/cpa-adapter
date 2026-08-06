# 检视报告

## 概要

检视 cpa-adapter c-shared 插件首批两个适配器（reasoning_content、agent_message）及其配置、注册、生命周期、管理 API、c-shared ABI 实现。整体架构清晰、契约遵守基本正确、单测覆盖了关键路径。但发现两个阻塞问题均位于管理 API 路径（`management_handler.go`）：一是接收到的 `Path` 是完整 URL（含 `/v0/management` 前缀），switch 永不命中；二是返回值结构不是 host 期望的 `ManagementResponse`，两个端点实际都返回空 200。这两个问题导致 README/计划承诺的「可观测」能力完全不可用，必须在准入前修复。

## 需求对齐

- reasoning_content adapter：两遍扫描、带 tool_calls 的 assistant 补 fallback / 复用最近 reasoning、幂等、模型/format gating、保守默认 `deepseek*`，与 research/plan 一致。DeepSeek 在 host 无专门 executor fallback（kimi executor 仅服务 kimi 模型），插件填补真实空白，无重叠。
- agent_message adapter：`agent_message` → `message/role=user`、折叠 input_text + 可解析 encrypted_content、opaque 不伪装、幂等、默认 `deepseek*` + `exclude gpt-*`，与 research/plan 一致。与 host 已有的 `RewriteCodexMultiAgentV2Input`（受 `CodexAPIKeyModelIsCompat` 控制）语义近似但互补：兼容模型路径下 host 先转换，插件幂等 no-op；非兼容路径下插件兜底。无冲突。
- RequestNormalizer 契约：空/nil body → `okEnvelope(struct{}{})`（Result=`{}`，解码为 `PayloadResponse{Body:nil}`）→ host no-op；非空 body → `okEnvelope(PayloadResponse{Body: normalized})`（base64 编码），host 采纳。正确。
- c-shared ABI：`cliproxy_plugin_init` / `cpaAdapterCall` / `cpaAdapterFree` / `cpaAdapterShutdown` 与官方 C 示例 `examples/plugin/request-normalizer/c` 结构一致；`C.CBytes`/`C.free` 配对正确。
- 管理可观测 API：**契约遵守失败**，见阻塞问题 B1/B2。

## 阻塞问题

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |
| B1  | `plugin/management_handler.go:44-55`（`handleManagementHandle` 的 `switch req.Path`） | host `ServeManagementHTTP` 透传的是完整 `r.URL.Path`（例如 `/v0/management/adapter/apply-count`），而 switch 匹配的是 `/adapter/apply-count`、`/adapter/config`，两者永不相等，两个端点恒返回 `not_found`。证据：`internal/pluginhost/management.go:255-257` 构造 `ManagementRequest{Path: r.URL.Path}`；`internal/api/server_management.go:240` + `:259` 经 `pluginManagementNoRoute` 调 `ServeManagementHTTP`，未剥离前缀。README 与计划承诺的 `/v0/management/adapter/apply-count`、`/adapter/config` 可观测能力完全不可用。 | 在 switch 前剥离 `/v0/management` 前缀，或直接把 case 改成完整路径 `"/v0/management/adapter/apply-count"`、`"/v0/management/adapter/config"`。建议前者（更健壮、与注册时 `normalizeManagementRoute` 的前缀剥离逻辑对称）。需补一条单测覆盖完整路径输入。 |
| B2  | `plugin/management_handler.go:46-54`（`okEnvelope(map[string]any{...})` 与 `okEnvelope(cfg)`） | host `callPlugin[pluginapi.ManagementResponse]` 把 `envelope.Result` 反序列化为 `pluginapi.ManagementResponse{StatusCode,Headers,Body}`（`internal/pluginhost/rpc_client.go:566` + `sdk/pluginapi/types.go:1297`）。当前返回的 `{"hits":...}` / Config 对象没有任何字段能与 `StatusCode/Headers/Body` 对应，解码得到零值 `ManagementResponse`（Body=nil、StatusCode=0），host 回写空 body + 200。apply-count 与 config 两个端点即便路径修复后仍输出空响应。 | 用 `pluginapi.ManagementResponse` 包装返回：`Body` 放 JSON 字节、`Headers` 至少设 `Content-Type: application/json`、`StatusCode` 显式 200。例如 `okEnvelope(pluginapi.ManagementResponse{StatusCode: 200, Headers: http.Header{"Content-Type":{"application/json"}}, Body: <json marshaled map or cfg>})`。注意 `Body []byte` 在 JSON 序列化时是 base64，host 端 `escapeManagementResponseBody` 会原样写出。 |

## 建议修改

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |
| S1  | `plugin/adapter/reasoning_content.go:49-52`（first pass `latestReasoning = r.String()`） | 未校验 `r.Type == gjson.String`。若 `reasoning_content` 是对象/数字，`r.String()` 会返回其 JSON 文本并被当作字符串回写，产生语义不一致。DeepSeek 实际为字符串，属边角，但与 adapter-2 `collectAgentMessageText` 对 `enc.Type != gjson.String` 的显式判型不对称。 | first pass 同样判 `r.Type == gjson.String` 再赋值，非字符串跳过（不参与「最近」候选）。 |
| S2  | `plugin/adapter/reasoning_content.go:92-112`（`itoa`） | 重新实现 `strconv.Itoa`，注释称「不引入 strconv 热路径」，但 `strconv.Itoa` 本就极轻量且 stdlib 零额外开销，属过早优化/坏味道；`neg := i<0` 分支对消息数组索引永远不会触发（死代码）。 | 直接用 `strconv.Itoa(i)` 删除自实现；或保留但删除无意义的负数分支。 |
| S3  | `plugin/adapter/agent_message.go:116`（`strings.Join(texts, "\n")`） | input_text 常带尾随换行（如 `"Payload:\n"`），与下一段 `\n` 拼接产生双换行；虽不影响功能，但用户可见文本会有多余空行。 | 拼接前对各段做 `strings.TrimRight(t, "\n")` 再用 `\n` join，或用单空行分隔。 |
| S4  | `plugin/config/config.go:71-86`（`MatchesGlobs` 空 patterns = 不匹配） | 设计上空 patterns 表示「不启用」是保守的，但 `formatMatches`（`util.go:8`）空 list 回退到 `def`。两个匹配器对「空」语义不一致：模型 allowlist 空永不命中、format 空命中默认。对用户而言易混淆。 | 统一语义或在 README/ConfigField 描述中明确：`models` 空=禁用、`to_formats` 空=仅默认格式。 |
| S5  | `plugin/capabilities.go:29-33`（ConfigField 仅声明顶层 3 个对象字段） | 嵌套字段（`models`/`to_formats`/`fallback`/`reuse_latest_reasoning`/`exclude_models`）未声明，management UI 无法直接编辑。 | 当前 `ConfigField` 结构无嵌套 `Fields`，若 host UI 需要细粒度编辑，可考虑拆成扁平点路径字段（如 `reasoning_content.models`）。若 host UI 只读 YAML 则可不动，但应在 README 说明。 |
| S6  | `plugin/`（main 包）无任何单测 | normalize_handler、management_handler、lifecycle 的 JSON 编解码、envelope 构造、路径分发完全无测试覆盖，B1/B2 正是因此遗漏。 | 至少补一条 `handleManagementHandle` 端到端单测：构造完整路径请求，断言返回 `ManagementResponse` 且 Body 非空。normalize_handler 补一条「空 body → no-op envelope」与「有改动 → PayloadResponse」单测。 |

## 非阻塞问题

| ID  | 位置 | 问题 | 建议 |
| --- | ---- | ---- | ---- |
| N1  | `plugin/adapter/registry.go:77-95`（`Normalize` 在 `!a.Applies` 时 `recordIdle`，`changed=false` 时 `recordSkip`） | 命名语义可商榷：Applies=false 记为 idle，但 Applies=true 且无改动记为 skip。用户看到「skip」可能误以为格式/模型不匹配。 | 可在 management 响应里附简短说明，或把「Applies=true 但无改动」记为 `idempotent` 与 `skip` 区分（Counter 已有 idle 字段，命名可优化）。 |
| N2  | `plugin/lifecycle.go:18`（`var global = &pluginState{regs: adapter.NewRegistry()}`） | 包级可变全局状态使并发测试与多实例隔离困难。c-shared 单实例模型下可接受。 | 维持现状即可；若未来需要多实例需重构。 |
| N3  | `plugin/plugin.go:45`（`cliproxy_plugin_init` 忽略 `host_api`） | 合理简化（本插件无 host callback 需求），但若后续需要 host.log/host.http 等回调需重新引入。 | 在 AGENTS.md 记一句「当前不使用 host callback，如需启用需在 init 中保存 host_api」。 |
| N4  | `plugin/adapter/reasoning_content.go:62-86`（second pass） | 两遍扫描中 first pass 收集的是「整个会话最近非空 reasoning」，含目标 tool_calls 消息之后的 reasoning。多轮场景下可能用更靠后的 reasoning 填充靠前的空位。与 research「与 kimi 一致」描述一致，kimi executor 同样如此，行为可接受。 | 如需更精确可改为「目标消息之前最近」，但会偏离与 kimi 的一致性；建议保持现状并在注释说明「最近=全对话最近」。 |
| N5  | `registry.json` / `README.md` | `logo: "logo.png"` 但仓库未见 `logo.png` 资源。 | 确认 logo 资源是否计划补；否则从 registry.json 移除该字段避免 Plugin Store 404。 |

## 准入结论

**结论**：`不准入`

**说明**：存在 2 个阻塞问题（B1 管理路径不匹配、B2 管理响应结构错误），均位于 `plugin/management_handler.go`，导致 README/计划承诺的可观测 API 完全不可用，且无任何单测覆盖该文件故未被发现。修复 B1/B2 并补相应单测后重新检视。其余实现（adapter 正确性、RequestNormalizer 契约、c-shared ABI、与 host 既有逻辑的互补关系）均无阻塞性问题。
