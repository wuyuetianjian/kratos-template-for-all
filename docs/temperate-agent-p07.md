# P07 Agent Runtime

每日 Agent Token 总额度按用户账号和 UTC 日期累计，账号下的所有 Agent 和模型共用。AI 设置中的每日额度作为默认值，管理员可在用户管理编辑个人额度。填写正整数覆盖默认值，清空恢复默认。保存后下一次运行立即读取新值并沿用当天已预留的用量。单次运行最多预留单次上限与当天余额中的较小值，恢复审批沿用该次运行的额度；低于单次预算上限的当日余额仍可用于发起新运行。已有运行沿用保存时的兼容处理。用量页面显示个人实际生效的每日限额。

对应路线图 P07-01 至 P07-12，使用 V4 的 Agent、Tool Gateway、MCP、审批和委托身份契约。现有 P03 基础对话兼容保留。配置 Agent 复用 P02 模型网关、P04 会话与资源授权及 P06 检索。

- 管理 API 支持 Agent 新建、查询、编辑和停用。Agent 绑定模型、数据集、允许工具、系统指令与运行预算。运行固定到 Agent 和模型版次，配置发生变化时已有运行停止。
- 工具注册基于系统注册、Agent 绑定、平台权限与源数据范围的交集。内置知识工具仅接收查询参数，调用 P06 检索，引用含版本及权限凭据。工具上下文从当前会话与运行派生。用户只能读取仍获授权的引用及关联回答。
- MCP 使用官方 Go SDK 的 Streamable HTTP 客户端。管理员配置每个允许工具的 HTTPS 端点、CIDR、参数 Schema、固定授权目标、输出分级和凭据。远端工具均需审批，凭据与短时签名委托来自服务端。禁用模型注册任意端点、工具发现后自动开放和自动重试外部动作。
- 持久化待审批执行及恢复信息。所有者在同一个有效会话审批，审批与标准化参数摘要、运行、模型和工具绑定。恢复事务一次性消费，执行前重查权限。工具日志记录名称、状态和耗时，省略原始参数和结果。配额、调用超时和并行运行上限由主库设置。
- AI 设置配置运行限额与 MCP，保存前校验，凭据加密。Agent 管理及对话页接入现有权限和主题。暂不运行测试或外部联调。

## 部署和配置

1. 应用 Ent 迁移。新增 `ai_agents`、`ai_approvals`、`ai_tool_executions` 和 `ai_run_quotas`，并扩展现有会话、运行和消息字段。个人额度需要 `auth_users.daily_ai_token_budget` 和 `ai_runs.token_budget`，已有记录会继承默认额度。启用 JWT 鉴权并配置凭据加密根密钥。
2. 在「管理后台 → AI 设置 → Agent 运行」启用运行。AI 总开关、对话和授权中心也需启用。使用 `s` 格式填写超时和审批有效期，审批有效期不得超过对话运行上限。配置保存前校验，保存后即时应用。配置 Agent 运行预算按用户和 UTC 日期预留，提交一次运行扣除一次预留额度，完成后保留预留记录。基础对话保留 P03 行为。
3. 在「Agent 配置」创建 Agent，绑定已启用且已批准内部数据的 LLM、允许的工具和数据集。每个数据集在 P04 来源策略的 `agents` 中配置实际 Agent ID、工具名和必要动作。知识检索还需启用 P06 并配置同一个来源和数据集。用户须具有对应的数据集及资源 ACL。
4. 管理员需要 `ai.agent.manage` 和相关 Registry RPC 权限。运行用户需要 `ai.agent.run`、`ai.model.use` 和对应会话 RPC。调用工具需要 `ai.tool.execute` 与底层来源权限。审批还需要 `ai.agent.approve` 以及读取审批、批准和恢复的具体 RPC 权限。

Agent 更新或停用会失效旧运行。配置 Agent 的执行进度经 SSE 推送，最终回答在完成授权复核后发送。已引用资料的回答带权限来源保存，重新读取时再次核验权限，后续模型上下文不携带这类历史回答。

## MCP 工具

在运行设置注册工具别名、远端工具名、固定 HTTPS 地址、允许的 CIDR、参数 JSON Schema、固定来源/数据集/资源及返回内容分级。参数 Schema 的根必须为对象并设置 `additionalProperties: false`。使用独立的写入凭据字段保存访问令牌。换地址或 CIDR 时重新提供令牌。

P04 来源策略应给运行 Agent 和工具绑定 `tool` 与 `retrieve`，数据集和资源 ACL 也要授予对应操作，MCP 输出才能参与回答。本实现使用 MCP Go SDK v1.6.0 的 Streamable HTTP。只处理受限的文本结果，关闭独立通知流与自动重连，拒绝重定向。每个注册的 MCP 调用都需要一次性批准。已有受权工具结果的调用链禁止继续向 MCP 发送参数。[MCP Go SDK v1.6.0](https://github.com/modelcontextprotocol/go-sdk/tree/v1.6.0)

远端应验证 Bearer 凭据及 `tools/call` 的 `_meta["io.temperate/delegation"]`。值为 `base64url(payload).base64url(signature)`，签名用同一工具令牌及 HMAC-SHA256 计算，签名输入是 `temperate-mcp-delegation-v1` 加一个 NUL 字节及原始 JSON payload。验证短时有效期、audience、工具、固定目标和参数 SHA-256，按 `execution_id` 拒绝重放。应使用远端自身的用户身份权限再次校验资源与操作。调用失败或断线后需先核对远端执行结果再发起新的操作。

## API

- Agent CRUD 使用 `/v1/ai/agents`，停用保留历史。普通用户通过 `/v1/ai/chat/agents` 查看可用 Agent，并在创建会话时传入 `agent_id`。工具列表使用 `/v1/ai/tools?agent_id=...`。
- 等待审批时通过 `GET /v1/ai/runs/{id}/approval` 读取工具、标准化参数与摘要。使用 `POST /v1/ai/runs/{id}/approve` 提交 `approval_id`、`digest` 和决定。批准后使用同一会话向 `POST /v1/ai/runs/{id}/resume` 提交 `approval_id`，继续接收 SSE。
- `GET /v1/ai/runs/{id}/tools` 返回持久化状态及时间。 `GET /v1/ai/usage` 返回本用户的当日预留额度及活动运行数量。审批和工具日志仅保存必要的去敏元数据，审批结束后清除供审核的标准化参数。

构建验证覆盖本地 Go 与前端编译，真实模型、知识来源和 MCP 未联调，测试按当前交付范围延后。

Agent 执行不设置固定模型调用轮次，由运行截止时间、Token 预算、并发配额和工具审批控制。已有 `max_steps` 字段仅供兼容旧配置和客户端，运行时忽略。
