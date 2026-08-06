# 260807 cpa-adapter Plan

## 概述

`cpa-adapter` 是 CLIProxyAPI 的 c-shared 插件，在网关层为第三方模型提供中介适配。首批两个适配器（adapter）均通过 **RequestNormalizer** 能力实现（唯一能看到"翻译后 provider payload"的插件钩子），零侵入、可独立开关、模型/格式可配。

## 用户视角

### 安装

放入 `plugins/<GOOS>/<GOARCH>/`，host 启动自动加载；或经 Plugin Store 安装。在 `config.yaml`：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-adapter:
      enabled: true
      reasoning_content:
        enabled: true
        models: ["deepseek*"]            # glob 匹配上游模型名；空=不启用
        to_formats: ["openai"]          # 只在翻译为 openai chat 时生效
        fallback: "[reasoning unavailable]"
        reuse_latest_reasoning: true
      agent_message:
        enabled: true
        models: ["deepseek*"]            # 第三方 Responses provider
        to_formats: ["openai-response"]
        exclude_models: ["gpt-*"]       # 排除 OpenAI 原生 endpoint
```

### 行为

- **adapter-1**：Claude/Claude-Code → DeepSeek 时，第二轮起带 tool_calls 的 assistant 消息自动补 `reasoning_content`，消除 400。
- **adapter-2**：Codex V2 → DeepSeek 时，`agent_message` item 被改写为标准 `message/role=user`，子代理能收到任务文本。

### 可观测

`/v0/management/adapter/apply-count` 返回各 adapter 命中/跳过/幂等计数，便于确认是否生效。

## 架构

```
plugin/
  plugin.go              c-shared 入口（//export），dispatch method
  capabilities.go        registration（RequestNormalizer=true）
  envelope.go            okEnvelope / errorEnvelope
  lifecycle.go           pluginState、configure、shutdown
  config/config.go       YAML 解析 + 默认值
  adapter/
    registry.go           adapter 接口 + 执行链
    registry_test.go
    reasoning_content.go   adapter-1 实现
    reasoning_content_test.go
    agent_message.go        adapter-2 实现
    agent_message_test.go
cmd/build/main.go       跨平台构建
docs/config.example.yaml
Makefile
registry.json
go.mod
```

### 能力注册

```go
type registrationCapability struct {
    RequestNormalizer bool `json:"request_normalizer"`
}
```

host 经 `MethodRequestNormalize` → `handleNormalizeRequest` → adapter registry。

### 适配器接口

```go
type adapter interface {
    Name() string
    Applies(req pluginapi.RequestTransformRequest, cfg config.Config) bool
    Apply(req pluginapi.RequestTransformRequest, cfg config.Config) ([]byte, changed bool, err error)
}
```

registry 顺序执行：先 reasoning_content，再 agent_message。每个 adapter 返回 changed 时写回 body 传给下一个；返回 changed=false 表示未命中（幂等/无 tool_calls/无 agent_message）。host 只要 `len(resp.Body)>0` 就采纳。

### adapter-1：reasoning_content 修复

仅当 `Applies`：`ToFormat=="openai"` 且 model 匹配 allowlist。

Apply（gjson + sjson）：

1. `messages` 非数组则 no-op
2. 先一遍扫描记录"最近非空 reasoning_content"（与 kimi 一致）
3. 再遍历 assistant + tool_calls 消息：
   - `reasoning_content` 缺失/空 → 若 `reuse_latest_reasoning` 且有 latest，用 latest；否则用 `fallback`
   - 已有非空值 → 不动（幂等）
4. 至少一条改动才写回 body

只在**带 tool_calls 的 assistant**上动刀，避免污染普通文本轮次。

### adapter-2：agent_message 转换

仅当 `Applies`：`ToFormat=="openai-response"` 且 model 匹配 allowlist 且不命中 exclude。

Apply：

1. `input` 非数组则 no-op
2. 遍历 `input[]`，对 `type=="agent_message"` 的 item：
   - 收集 content 中所有 `input_text` 文本
   - 若 `encrypted_content` 是非空字符串 → 当作明文文本拼入（可转换）
   - 若 `encrypted_content` 为 null / 非字符串 / 缺失 → 视为不可解析 opaque，**不转换**（保持原样）
3. 可转换：改写为 `{type:"message", role:"user", content:[{type:"input_text", text:<拼接文本>}]}`
4. 已是 message/user → 不动（幂等）
5. 至少一条改动才写回

转换后语义：把 V2 加密任务变成普通用户消息，与 #4801 期望对齐。

## 实现步骤

1. 项目脚手架：`go.mod`、Makefile、registry.json、`cmd/build/main.go`、`.github/workflows/ci.yml`
2. `config/config.go` + test
3. `adapter/registry.go` + test
4. `adapter/reasoning_content.go` + test（覆盖：补 fallback、复用 latest、幂等、无 tool_calls 跳过、非 allowlist 跳过）
5. `adapter/agent_message.go` + test（覆盖：明文折叠、opaque 保留、幂等、非 Responses 跳过、exclude 命中跳过）
6. `plugin.go` / `capabilities.go` / `envelope.go` / `lifecycle.go`
7. README + config.example.yaml + AGENTS.md
8. `make test` + `go vet` + 构建单平台验证

## 测试策略

- 单测：每个 adapter 用真实 JSON fixture 跑，断言输出与原 body 相等性
- 边界：空 input、非数组、opaque encrypted_content、幂等二次转换
- 不做真机测试（用户负责）

## 配置字段（ConfigField 声明给 management UI）

- `enabled`
- `reasoning_content.enabled` / `.models` / `.to_formats` / `.fallback` / `.reuse_latest_reasoning`
- `agent_message.enabled` / `.models` / `.to_formats` / `.exclude_models`

嵌套对象用 `ConfigFieldTypeObject`。

## 依赖

- `github.com/router-for-me/CLIProxyAPI/v7 v7.2.93`
- `github.com/tidwall/gjson`、`github.com/tidwall/sjson`（host 已传递依赖，无新增）

## 非目标

见 research.md。
