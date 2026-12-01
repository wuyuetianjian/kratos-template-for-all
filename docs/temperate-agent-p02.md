# P02 模型中心

对应路线图 P02-01 至 P02-10。先定义存储、API 和安全边界，再实现 Provider、Wire 装配和后台页面。本轮保留标准功能，测试执行延后。

## 存储与管理接口

- Ent `ai_models` 保存 LLM、Embedding 或 Rerank 的模型定义、加密凭据、配置版本、审批、启停和分类默认项。读取运行时策略走主库。修改通过期望版本 CAS，删除采用停用和软删除，清除凭据。
- `/v1/ai/models` 提供列表、新建、查询、更新、删除、凭据轮换、审批、默认模型及能力检测接口，沿用 Kratos HTTP/gRPC 和已有 RBAC operation。管理接口限已认证用户。`ai_models` 权限模块可按操作独立授权。运行时使用 `ai.model.use`。审批和外发审计记录模型 ID、版本、数据分级与决策。
- API Key 仅写入，使用服务配置提供的 AES-256-GCM 密钥环加密并绑定记录 ID。响应仅提供是否已配置。配置变更及凭据轮换递增版本，旧审批和 Provider 实例随即失效。

## 出站与适配器

本机 Ollama 可以通过专用回环 HTTP 端点连接。管理员须登记完整模型 Base URL、字面回环 IP、显式端口、只覆盖该 IP 的一条 CIDR，并选择 `isolated` 和允许 HTTP。例如 `http://127.0.0.1:11434/v1` 对应 `127.0.0.1/32`。回环端点只允许公开及内部数据，域名解析到回环和其他模块的出站规则仍按现有安全策略处理。

- 运行时只通过模型网关调用分类匹配、已启用且已审批的模型。审批绑定当前版本和数据分级。默认模型按模型类型选择。凭据、端点及实际连接地址均受策略约束。
- 服务配置列出允许的精确 Base URL、连接 CIDR、网络分区、部署区域和保留策略。禁用环境代理和重定向，连接时解析并拨打验证过的地址。仅显式获准的内部规则可使用 HTTP。
- 内置适配器通过共同的受限 HTTP transport 实现对话、SSE、Embedding 和独立的 Rerank 端点。LLM、Embedding、Rerank 各有类型接口。能力检测发送固定合成载荷并返回结果摘要。P02 推理网关由服务内部调用，OCR 尚无适配器。自定义适配器通过服务启动代码注册，并使用同一个受控 Requester。Eino 接入随 P03 会话运行时实现。[Chat Completions](https://developers.openai.com/api/reference/resources/chat) · [Embeddings](https://developers.openai.com/api/reference/resources/embeddings) · [Rerank](https://docs.cohere.com/reference/rerank)

## 部署配置

应用新的 Ent `ai_models` 表结构后启用 `ai.enabled`。使用项目现有 `data.database.auto_migrate` 或部署环境的 Ent 迁移流程。管理 API 依赖 `data.api.auth` 提供已验证的用户身份。总开关、模型出站列表和限额从数据库中的 [AI 设置](temperate-agent-p05.md#数据库配置) 读取，保存后即时生效。凭据加密密钥环由部署环境提供。模型定义和审批单独保存在数据库，提交后即时生效。

- `ai.model_center.endpoints` 每项提供 `base_url`、`cidrs`、`zone`、`region` 和 `retention_policy`。域名解析所得地址须命中 CIDR。HTTPS 是外部模型和机密／受限数据的要求。可信内部开发端点可显式配置 `allow_insecure_http` 供公开或内部数据使用。
- `credential_key_env` 将密钥 ID 映射到进程环境变量名，变量值为 Base64 编码的 32 字节密钥。通过 `active_credential_key_id` 指定加密所用密钥。更换加密密钥时先同时加载新旧 ID，再逐个轮换模型凭据并重新审批，全部迁移后清除旧 ID。
- `max_timeout_seconds` 和 `max_response_bytes` 限制 Provider 调用。HTTP 模型能力检测复用 `server.http.external_settings_timeout`，与模型保存前的连接验证使用相同的传输时限。模型自身超时及反向代理超时仍生效。

DB 变更以生成的 Ent 表结构为准，回退时可在「AI 设置」保存关闭 AI 总开关的设置，即可停用模型中心并保留 `ai_models` 记录。

## API 使用

- `GET /v1/ai/models` 接收 `kind`、`after_id`、`page_size`，下一页使用 `next_after_id`。
- `POST /v1/ai/models` 接收 `definition` 和可选的 `api_key`。读取响应只含 `has_api_key`。
- `PATCH /v1/ai/models/{id}` 接收 `version`、`definition`、可选的 `update_mask`。路径相对于模型定义，`*` 表示完整替换。所有变更需要响应中的当前版本，过时版本返回 409。
- `POST /v1/ai/models/{id}/rotate-key|approval|default|check` 分别处理凭据、数据分级审批、分类默认与能力检测。空凭据表示清除密钥，空分级列表表示撤销审批。
- `DELETE /v1/ai/models/{id}?version=…` 软删除模型并清除凭据和默认设置。

模型中心仅在运行时网关执行批准后的外发。租户和外部数据源 ACL 随授权中心接入，P02 能力检测使用合成数据。

## 交付校验

已生成 Ent、Protobuf、OpenAPI 和 Wire。后端使用 Go 1.26.4 构建通过。前端构建和 lint 通过。本轮按要求延后测试及真实模型联调。

## 本地 VS Code 调试的凭据加密

保存模型或 Brave 等外部服务的密钥前，后端须加载有效的加密密钥环。本地开发可在 Git 忽略的 `configs/config.local.yaml` 中登记 `ai.model_center.active_credential_key_id` 与 `credential_key_env`。环境变量从后端根目录的 `.env` 读取，VS Code 的 Go 启动项通过 `envFile` 加载。变量值为 Base64 编码的 32 字节随机密钥。调整后需重启调试会话。保留现有密钥以读取数据库中已保存的凭据。
