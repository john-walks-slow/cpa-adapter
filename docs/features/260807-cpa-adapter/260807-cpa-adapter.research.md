# 260807 cpa-adapter Research

## 目标

在 CLIProxyAPI 网关层提供中介适配插件，首批缓解：

1. DeepSeek thinking + tool call 时 `reasoning_content` 必须回传导致的 400 硬失败
2. Codex MultiAgentV2 对第三方 Responses provider 投递 `agent_message` 导致子代理收不到任务

## 问题 1：DeepSeek `reasoning_content` 硬失败

### 现象

DeepSeek thinking 模式下，历史中带 `tool_calls` 的 assistant 消息若缺失非空 `reasoning_content`，上游返回：

```text
400 invalid_request_error: The reasoning_content in the thinking mode must be passed back to the API.
```

### 根因

1. Claude/Anthropic 协议的 thinking block 被翻译为 OpenAI chat 时，无签名 thinking 被丢弃
2. 工具调用轮次未产生 thinking 时，`reasoning_content` 完全缺失
3. 客户端（Claude Code / OpenCode / pi）不会主动回放该字段

### 上游参考

| 来源 | 状态 | 要点 |
|------|------|------|
| [CLIProxyAPI#4776](https://github.com/router-for-me/CLIProxyAPI/issues/4776) | open | Anthropic→OpenAI 翻译缺失 `reasoning_content` |
| [CLIProxyAPI#4811](https://github.com/router-for-me/CLIProxyAPI/issues/4811) | Fixed | pi + DeepSeek V4 同样 400 |
| [CLIProxyAPI#3710](https://github.com/router-for-me/CLIProxyAPI/issues/3710) | closed | Responses→Chat 的 reasoning 回放 |
| Kimi executor fallback | 本地 v7.2.93 | 对缺省 reasoning 填 `"[reasoning unavailable]"` |

### 缓解策略

在网关层对**翻译后的 OpenAI chat payload** 做防御：

- 遍历 `messages[]`
- 对 `role=assistant` 且存在 `tool_calls` 的消息：
  - 若 `reasoning_content` 不存在或为空字符串，则写入 fallback（默认 `"[reasoning unavailable]"`）
  - 若上一轮 assistant 有 reasoning，优先复用最近非空 reasoning（与 kimi 一致）
- 不修改无 tool_calls 的消息
- 默认按 model 名匹配（`deepseek*` / 可配置 allowlist）

## 问题 2：Codex 第三方模型 Subagent

### 现象

Codex MultiAgentV2 的 `spawn_agent` / `followup_task` / `send_message` 创建子代理线程成功，但子代理回复“没有任务”。

### 根因

V2 任务以 Responses 私有 item 投递：

```json
{
  "type": "agent_message",
  "content": [
    {"type": "input_text", "text": "Message Type: NEW_TASK ... Payload:"},
    {"type": "encrypted_content", "encrypted_content": "<任务文本>"}
  ]
}
```

OpenAI 端可解密；DeepSeek 等第三方 Responses 实现：

1. 不消费 `encrypted_content`
2. 甚至忽略整个 `agent_message` item（实测把 `encrypted_content` 折叠成明文 `input_text` 仍不可靠）

### 上游参考

| 来源 | 状态 | 要点 |
|------|------|------|
| [CCanxue/codex-deepseek-subagent-fix](https://github.com/CCanxue/codex-deepseek-subagent-fix) | 社区补丁 | 非 OpenAI 时改用 `UserInput` 直投 |
| [CLIProxyAPI#4801](https://github.com/router-for-me/CLIProxyAPI/issues/4801) | closed | Responses→Responses 跳过 `agent_message` 转换 |
| openai/codex#36586 / #36382 | upstream | DeepSeek subagent / 工具静默问题 |

### 网关层可做 vs 客户端补丁

| 路径 | 可靠性 | 说明 |
|------|--------|------|
| Codex 核心补丁：非 OpenAI 用 UserInput 投递 | 高 | 根治；需本地编译 codex |
| 网关：`agent_message` → 标准 `message/role=user` | 中 | 可缓解可转换文本；DeepSeek 对 `agent_message` 本身不友好，**必须改 type** |
| 网关：仅折叠 `encrypted_content` 为 `input_text` | 低 | 实测 DeepSeek 仍忽略 |

**本插件采用网关层 type 转换**（可转换文本变成标准 user message），与 #4801 期望行为对齐。

转换规则：

1. 仅处理 Responses 格式 body（存在 `input[]`）
2. 对 `type=agent_message` 的 item：
   - 抽取 content 中 `input_text` + 可解析的 `encrypted_content` 文本
   - 拼成单个 `input_text`
   - 改写为 `{type:"message", role:"user", content:[{type:"input_text", text:"..."}]}`
3. 若 content 为空或全是不可解析 opaque，保持原样（不伪装）
4. 幂等：已是 `message/user` 的不重复处理
5. 默认仅对 non-OpenAI 目标模型启用（model 名匹配 / 配置）

## CLIProxyAPI 插件钩子选型

本地 SDK：`github.com/router-for-me/CLIProxyAPI/v7@v7.2.93`

| 钩子 | Body 时机 | 是否适合 |
|------|-----------|----------|
| `request.intercept_before` | 源格式 | 否：翻译前，字段形态未知 |
| `request.intercept_after` | 源格式（选凭据后） | 否：同样是源格式 |
| **`request.normalize` (RequestNormalizer)** | **翻译后的 provider payload** | **是** |
| `response.intercept` | 客户端响应 | 问题 1 可选用于缓存 reasoning，但非必须 |

所有 executor 走 `sdktranslator.TranslateRequest` → 内建翻译 → `hooks.NormalizeRequest`。

RequestNormalizer 请求字段：

```go
type RequestTransformRequest struct {
    FromFormat string
    ToFormat   string // "openai" | "openai-response" | "claude" | "codex" | ...
    Model      string // 上游执行模型名
    Stream     bool
    Body       []byte
}
```

**无 provider/metadata**。匹配只能靠：

- `ToFormat`（协议）
- `Model`（名称 pattern）
- 配置 allowlist / denylist

## 相关本地代码

| 路径 | 用途 |
|------|------|
| `my-cpa/plugin/` | 既有 c-shared 插件 ABI 样板 |
| `sdk/pluginabi/types.go` | Method 常量、Envelope |
| `sdk/pluginapi/types.go` | Capability 接口与 request/response 类型 |
| `internal/pluginhost/rpc_schema.go` | capability JSON 字段名 |
| `sdk/translator/registry.go` | NormalizeRequest 调用点 |
| `internal/runtime/executor/kimi_executor.go` | reasoning_content fallback 参考实现 |
| `sdk/api/handlers/openai/openai_responses_websocket_toolcall_repair.go` | Responses tool call 修复模式参考 |

## 依赖与版本

- Go 1.26
- CLIProxyAPI v7.2.93（用户当前 my-cpa 使用版本）
- 轻量 JSON：`tidwall/gjson` + `tidwall/sjson`（与 host 一致；宿主已 vendored 于 SDK 传递依赖）

## 风险

1. **模型名匹配不可靠**：别名 / 模型池 / 同名跨 provider → 用配置 allowlist + 默认保守 pattern
2. **OpenAI 原生路径误伤**：agent_message 转换若命中官方 Codex/OpenAI endpoint 会破坏 V2 加密通信 → 默认排除 `gpt-*` / 可配置 denylist，或仅在 ToFormat=openai-response 且 model 匹配第三方时启用
3. **与上游修复重叠**：host 后续内建修复后，插件应可安全 no-op / 关闭
4. **真密文跨 provider**（OpenAI 父 → 非 OpenAI 子）：本地无法解密，插件不伪装明文
5. **RequestNormalizer 与内建翻译器顺序**：host 先内建翻译再调 plugin normalize；插件只做防御补丁，不替代翻译

## 非目标

- 不替代 Codex 源码补丁（UserInput 直投）的完整语义
- 不实现新的 executor / auth provider
- 不处理 response 侧 reasoning 注入（首批只修 request 硬失败）
- 不修改 my-cpa
