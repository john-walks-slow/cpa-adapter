# cpa-adapter

CLIProxyAPI 网关层中介适配插件。为第三方模型缓解协议级硬失败，首批三个适配器：

1. **reasoning_content adapter** — DeepSeek thinking + tool call 时，给带 `tool_calls` 的 assistant 消息补非空 `reasoning_content`，消除 `The reasoning_content in the thinking mode must be passed back to the API.` 400 硬失败。
2. **agent_message adapter** — Codex MultiAgentV2 投递给第三方 Responses provider 的 `agent_message` item，改写为标准 `message/role=user`，让子代理能收到任务文本。
3. **image_message adapter** — 文本模型请求中的图像 part 替换为诚实占位文本（strip 模式），避免图像漏到不支持视觉的上游导致 400 硬失败。

## 为什么需要

- Claude/Codex 客户端 → DeepSeek 时，第二轮起带工具调用的 assistant 消息缺 `reasoning_content`，上游硬失败（[CLIProxyAPI#4776](https://github.com/router-for-me/CLIProxyAPI/issues/4776)、[#4811](https://github.com/router-for-me/CLIProxyAPI/issues/4811)）。
- Codex MultiAgentV2 用私有 `agent_message`（`encrypted_content`）投递子代理任务，第三方 Responses provider 无法消费，子代理收不到任务（[CLIProxyAPI#4801](https://github.com/router-for-me/CLIProxyAPI/issues/4801)、[CCanxue/codex-deepseek-subagent-fix](https://github.com/CCanxue/codex-deepseek-subagent-fix)）。

## 能力选型

仅注册 **RequestNormalizer**（唯一能看到"翻译后 provider payload"的插件钩子）+ ManagementAPI。不启用 interceptor，零侵入。

## 构建

```bash
# 单平台
make build
# 或手动
CGO_ENABLED=1 go build -buildmode=c-shared -o bin/cpa-adapter.dll ./plugin
```

产物：`bin/cpa-adapter.{so,dylib,dll}`。

## 安装

将二进制放入 CLIProxyAPI 的 `plugins/<GOOS>/<GOARCH>/` 目录，host 启动时自动加载。

## 配置

见 [`plugin/docs/config.example.yaml`](plugin/docs/config.example.yaml)：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-adapter:
      enabled: true
      reasoning_content:
        enabled: true
        models: ["deepseek*"]
        to_formats: ["openai"]
        fallback: "[reasoning unavailable]"
        reuse_latest_reasoning: true
      agent_message:
        enabled: true
        models: ["deepseek*"]
        to_formats: ["openai-response"]
        exclude_models: ["gpt-*"]
      image_message:
        enabled: true
        models: ["deepseek*"]
        exclude_models: ["gpt-*", "claude-*", "gemini-*"]
        placeholder: "[image omitted: model does not support vision]"
```

字段：

| 字段 | 说明 |
|------|------|
| `reasoning_content.models` | glob 匹配上游模型名；空则不启用 |
| `reasoning_content.to_formats` | 仅在这些目标协议下生效（默认 `openai`） |
| `reasoning_content.fallback` | 无 reasoning 可复用时的填充值 |
| `reasoning_content.reuse_latest_reasoning` | 优先复用会话中最近的非空 reasoning |
| `agent_message.models` | 第三方 Responses provider 模型 glob |
| `agent_message.to_formats` | 目标协议（默认 `openai-response`） |
| `agent_message.exclude_models` | 排除的模型（默认 `gpt-*`，避免破坏 OpenAI 原生 V2 加密通信） |
| `image_message.models` | 不支持图像的模型 glob（默认 `deepseek*`）；空则不启用 |
| `image_message.exclude_models` | 视觉原生模型，防误伤（默认 `gpt-*`/`claude-*`/`gemini-*`） |
| `image_message.placeholder` | strip 占位文本（不伪装理解内容） |

## 可观测 API

所有路由需 management key 鉴权。

| Method | Path | 描述 |
|--------|------|------|
| GET | `/v0/management/adapter/apply-count` | 各 adapter 命中/跳过/未匹配计数 |
| GET | `/v0/management/adapter/config` | 当前生效配置 |

## 行为说明

### reasoning_content

仅在 `ToFormat=openai` 且模型匹配 allowlist 时生效。遍历 `messages`，对带 `tool_calls` 的 assistant 消息：缺 `reasoning_content` 时，优先复用会话最近非空 reasoning，否则用 fallback。无 tool_calls 的消息不动。幂等。

### agent_message

仅在 `ToFormat=openai-response` 且模型匹配 allowlist 且不命中 exclude 时生效。遍历 `input`，对 `type=agent_message` 的 item：把 `input_text` 和可解析的 `encrypted_content` 文本拼成单一 `input_text`，改写为 `{type:"message", role:"user", content:[{type:"input_text", text:...}]}`。**opaque encrypted_content（null/非字符串）不伪装明文**，保持原样由上游拒绝。幂等。

### image_message（strip 模式）

模型匹配 allowlist 且不命中 exclude 时生效（三种 ToFormat 都适用，不按协议过滤）。按目标协议遍历图像 part，替换为占位文本：

| ToFormat | 遍历位置 | 替换为 |
|----------|----------|--------|
| `openai` | `messages[].content[]` 中 `type=image_url` 或含 `image_url` 字段 | `{type:"text", text:"<placeholder>"}` |
| `openai-response` | `input[]` 的 message `content[]`、顶层独立 `input_image` item、`function_call_output/custom_tool_call_output.output[]` | `{type:"input_text", text:"<placeholder>"}` |
| `claude` | `messages[].content[]` 中 `type=image`，并递归 `tool_result.content[]` 嵌套 | `{type:"text", text:"<placeholder>"}` |

图像识别复用 host `isOpenAIImageToolResultPart` 的双判思路（type 名 + 字段存在性）。替换保持消息结构不塌缩；纯图像消息变为占位文本。**占位不伪装理解内容**。幂等。

## 测试

```bash
make test   # go test ./... -race
```

## License

MIT
