# P05 统一知识入库

对应路线图 P05-01 至 P05-14。沿用 P04 的来源和数据集控制面。入库内容暂限内联 UTF-8 纯文本和 Markdown。整合现有认证和主库校验，测试与真实环境联调延后。

1. 扩展来源策略、Service Account 动作和 Protobuf 管理与入库接口，定义资源、不可变修订、任务、Outbox 和同步运行存储。
2. 在事务中提交资源水位、幂等结果、ACL、墓碑和 Outbox。撤权、删除、移动先阻断；全量删除只在已确认的水位内对账。来源身份同步只收缩经过人工核验的绑定，组同步更新可用的外部组范围。
3. 带租约的 Worker 领取任务，复查账号、范围、版本与数据库状态，将文本分阶段写入私有 MinIO。原文准备完成后保留明确的待索引状态。P06 负责索引与检索发布。

来源、数据集、快照和授权模式由管理员配置。内容写入、ACL 发布、删除、移动、撤权、目录同步、对账和任务查询分别授权。

## 数据库配置

后台 AI 设置统一管理 P01–P05 的总开关、模型出站、对话、权限 Provider 和入库 Worker 存储配置。设置通过 API 保存为主库中的当前配置。首次启动时读取当前配置，之后保存成功即时应用。其他副本按部署配置刷新。[AI 配置热加载](temperate-agent-ai-reload.md)Provider 与 MinIO 的凭据加密写入同一事务，响应只返回配置状态。数据库连接与解密根密钥由部署环境提供。挂载文件可作为首次迁移的起点，已保存的数据库配置优先。P02 模型定义、P04 来源策略和身份审核继续保存在各自的数据库表中。

保存 AI 设置前，后端校验字段类型、已启用模块的必填项、范围与模块依赖。校验使用与服务启动相同的模型、对话、授权与入库配置规则，失败时返回相应模块及字段且不写入主库。

### 部署与后台操作

1. 应用生成的 Ent 结构，包括 `ai_runtime_settings`、`external_resources`、`knowledge_resource_versions`、`knowledge_ingestion_tasks`、`knowledge_sync_runs` 和 `knowledge_outbox`。本地可以使用现有 `data.database.auto_migrate` 流程。启用 `data.api.auth`。
2. 为部署注入现有模型凭据密钥环。在挂载配置的 `ai.model_center.credential_key_env` 中给出密钥 ID 与环境变量名，从环境变量提供 Base64 编码的 32 字节 AES 密钥，并用 `active_credential_key_id` 选定写入密钥。保留旧密钥以解密存量凭据。
3. 使用具备 `ai_runtime_settings:read` 和 `ai_runtime_settings:write` 的管理员账号打开 `/admin/ai-settings`。分别设置模型出站、对话、授权和入库模块。HTTP `GET /v1/ai/settings` 返回当前设置、凭据槽位和兼容字段 `restart_required`，后者表示本实例是否尚未应用保存的配置。HTTP `PUT /v1/ai/settings` 接收 `settings` 和可选的 `credentials`，保存当前配置。留空保留已配置凭据，显式清除会移除凭据。修改受信任端点或 CIDR 后，需要重新填写对应凭据。
4. 入库需要启用授权中心，且授权批次上限至少为 2。填写 MinIO 端点（主机或主机:端口）、私有桶、接入 CIDR 与两项凭据。TLS 使用可信证书。给 Worker 访问 `staging/` 和 `ready/` 前缀的最小权限，并为暂存前缀设置过期清理。入库轮询、操作超时、租约与重试间隔使用 Protobuf 秒格式，例如 `2s`。租约需大于操作超时。
5. 测试通过后保存。授权中心启用后，在「来源策略」按 ID 加载或新建来源，提交数据集、账号范围和 `ingestion` 策略。写入和 ACL 发布分别配置 P04 语义权限及对应数据集规则。删除、移动、撤权、目录同步、对账和任务读取还需要各自的 Knowledge Gateway 语义权限及 RPC 权限。

启用前检查端点连通性、服务凭据及 MinIO 桶权限。保存校验覆盖静态配置与启动条件。运行时网络和凭据权限由出站请求与任务状态反馈。

### 入库调用

HTTP 与 gRPC 契约见 [KnowledgeGatewayService](../api/knowledge/v1/ingestion.proto)。REST 单条及批量入库返回 HTTP 202。单条可用 `Idempotency-Key` 请求头或 `idempotency_key` 字段，批量使用每项的字段。每项有独立事务与结果，重放相同请求返回已有任务。内容使用 `security.classification` 指定分级，并提供对应 UTF-8 字节的 `sha256:` 摘要。新资源默认 generation 为 1，重建时需发送递增 generation、内容版本和完整的新 ACL。正文的 `resource_url` 只作引用信息。

账号首次上传可以省略 ACL，任务进入 `waiting_acl`。已存在资源更新正文时，应引用精确的已有 ACL 版本或完整替换 ACL。ACL 变更、移动、撤权和删除成功前先提交阻断。Worker 复核后生成 `ready_for_index`，该状态供 P06 消费。对账时先创建同步、发送带 `sync_id` 的入库请求、按顺序提交检查点，最后携带最终页号确认。全量删除需要来源开启完整快照并具备删除授权。

对象存储只有后端访问。物理对象清理与索引发布由后续阶段接手。目录身份和组快照用于由人工审核建立绑定后的权限收缩和组变更，身份同步请求本身不建立平台绑定。
