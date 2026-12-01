# P03 基础 Agent 对话

实现路线图 P03-01 至 P03-10。沿用 P01 开关和 P02 模型网关。完成构建校验，测试与真实模型联调延后。

## 会话与运行

- Ent 持久化会话、消息和运行。所有读取、写入、取消和删除都使用已验证的用户 ID。消息按会话序号排序。同一会话一次一个运行，启动和终止均在事务中提交。客户端请求 ID 提供幂等保护。历史上下文只包含已完成的对话轮次。
- Eino ADK Runner 使用 P02 网关适配器。模型选择固定到运行记录的模型 ID 与版本，替换配置后需开启新运行。聊天输入按 `internal` 分类，选择器仅显示可处理该级别的已批准 LLM。仅使用聊天历史与当前输入。
- 运行有持久化截止时间。显式取消、浏览器断线、超时进入对应终态。服务实例通过查询主库发现其他实例的取消操作，新请求可清理已过期的运行。已提交的终态优先。
- SSE 使用 `POST /v1/ai/chat` 和 Bearer 鉴权，复用会话检查、限流及 RBAC。提供运行开始、文本、用量、错误、取消和最终状态事件。终态可通过运行查询和会话历史恢复。
- Token 用量取自模型响应。未返回用量时表示未知。模型可在管理页面启用流式用量请求。

## 实施顺序

1. 生成会话 API、Ent 结构和部署配置。
2. 接入运行事务、Eino 模型桥接、鉴权 SSE、取消及历史查询。
3. 集成 Ant Design X 助手和模型选择，更新双语文档并执行构建校验。

## API 与部署

- `GET /v1/ai/chat/status` 返回功能可用状态和输入字节上限。`GET /v1/ai/chat/models` 返回获准处理内部聊天的模型标识、名称和默认状态。
- `GET|POST /v1/ai/conversations` 分页列出或新建会话。`GET|DELETE /v1/ai/conversations/{id}` 读取或归档本人会话。`GET /v1/ai/conversations/{id}/messages` 使用 `before_sequence` 查询更早消息。
- `POST /v1/ai/chat` 接收 `conversation_id`、可选的 `model_id`、`message` 和 UUID `client_request_id`。省略模型时使用获准处理内部数据的默认 LLM。使用同一请求 ID 重试时返回持久化运行快照。请求体不同时返回冲突。事件为 `run_started`、`text_delta`、`usage`、`error`、`run_cancelled`、`run_finished` 和 `run_snapshot`。
- `GET /v1/ai/runs/{id}` 查询本人运行。`POST /v1/ai/runs/{id}/cancel` 停止该运行。断线后以历史和运行查询为准。助手回答完整提交后才进入后续上下文，流式草稿随失败或取消丢弃。

启用前应用 Ent 的 `ai_conversations`、`ai_messages` 与 `ai_runs` 结构，为对话角色分配 `ai_conversations` 模块和 `ai.model.use` 对应权限，并在 P02 为模型批准 `internal`。开关为 `ai.enabled` 和 `ai.chat.enabled`，要求现有 `data.api.auth` 开启。在后台 [AI 设置](temperate-agent-p05.md#数据库配置) 的「对话」页配置开关、大小上限、上下文轮次、超时、取消轮询与心跳。保存后即时生效。

反向代理应传递 SSE 并允许部署所需的运行时长。运行上限取聊天配置与对应模型超时的较小值。心跳用于保持连接活跃，SSE 写入等待以心跳间隔为上限。HTTP 和 SQL 应用日志脱敏聊天正文，运行审计记录标识与状态。

模型管理中的 `report_stream_usage` 让兼容 Provider 接收流式用量选项。计数取自模型返回的输入、输出和总 Token。模型没有提供完整计数时用量保持未知。模型配置改变后，按 P02 流程重新审批。

依赖锁定为 Eino ADK 0.9.0、Ant Design X 2.0.0 与 Ant Design X SDK 2.0.0。[Eino ADK](https://www.cloudwego.io/docs/eino/core_modules/eino_adk/agent_quickstart/) · [Ant Design X](https://github.com/ant-design/x)

Ent、Protobuf、OpenAPI 和 Wire 已生成。前后端构建及前端 lint 已通过。本轮延后测试和真实模型联调。
