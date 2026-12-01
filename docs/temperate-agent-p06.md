# P06 向量索引与授权检索

对应 V4 第 31–40 章与路线图 P06-01 至 P06-15。复用 P05 原文和资源版本、P04 授权与实时 Provider、P02 模型审批以及 P01–P05 的数据库设置。保留标准文本和 Markdown 功能。测试与真实环境联调延后。

## 数据与索引

- 配置显式列出可处理的来源及数据集和最高分级。每个来源及数据集独立 Collection，Collection 同时按不可变 Embedding Profile 和代次区分。Profile 包含模型 ID、版本、维度、文本切片参数及编码器标识。路由保存在主库。
- Worker 对已就绪版本复核来源账号、ACL、对象摘要与模型权限。切片仅在单一资源内，按段落和字符边界产生。对象和向量有效后按权威版本 CAS 发布。向量 Payload 仅包含过滤及版本元数据。
- ACL 更新复用相同内容及 Profile 下的既有向量。撤权或删除先从权威层阻断，Worker 再清理向量。全量重建使用独立代次，覆盖验证后切换路由。回滚走同一重建和权威复核流程。

## 检索与配置

- 内部 Go 和 gRPC 提供稠密、关键词和混合检索、文档、分片、引用、数据集及授权检查。gRPC 需要现有的已验证用户会话及操作权限。用户在请求中仅提供来源、数据集和查询条件。
- 向量查询只在已获授权的发布版本内执行，两路使用相同过滤条件。混合检索使用 RRF。返回前复核发布状态和来源授权，只有通过验证的候选可读原文和送至已批准的重排模型。
- Qdrant 连接和密钥、Embedding Profile、重排、数据集范围和检索限额通过后台 AI 设置保存。脱敏响应只显示凭据状态。配置保存校验字段、地址、CIDR 和依赖。保存后即时加载设置。索引任务由管理员接口触发并查询。

## 部署和后台设置

1. 使用 Ent 迁移应用 `knowledge_vector_routes` 和 `knowledge_index_jobs`。部署启用 JWT 鉴权，将 gRPC 监听器限制在服务网络。给后端的 MinIO 账号授予已发布原文前缀的读取权限。
2. 部署锁定版本的私有 Qdrant。本实现使用 Qdrant 1.16 REST 中的命名稠密和稀疏向量、Query Points、Payload 索引与带完成确认的写入。Qdrant 地址填 HTTP(S) origin，凭据填独立的 API 密钥。HTTP 只允许明确列入 CIDR 的私网地址。生产使用 TLS。浏览器和外部同步账号无需 Qdrant 或 MinIO 网络访问。[Qdrant 1.16 Query Points](https://api.qdrant.tech/v-1-16-x/api-reference/search/query-points)
3. 在「模型中心」启用并批准 Embedding 模型，可额外配置独立的 Rerank 模型。在「AI 设置 → 知识检索」填写模型注册记录的 ID、审批后的当前版本及 Embedding 维度。查询文本最低按 `internal` 处理，每个数据集使用它与配置的最高分级中的较高值。原文按资源实际分级单独校验外发。模型端点、批准版本和分类由模型网关复核。
4. 给每个索引范围指定来源 ID、数据集 ID 和最高处理分级。资源携带 `security.model_policy_id` 时，只能进入配置了同一模型策略 ID 的范围。启用 AI 总开关、授权、知识入库和知识检索。保存校验模型、CIDR、参数和模块依赖。其他后端副本按配置间隔刷新。
5. 新范围首次创建暂存索引，读取 P05 已就绪内容。ACL 更新在既有代次复用向量。撤权及删除提交后，旧发布记录立即失效，Worker 后续按确定性点 ID 清理向量。写入租约、失败与退避状态保存在主库。

## 调用与索引运维

- 内部消费者通过 Go 接口或 `knowledge.v1.KnowledgeRetrievalService` 调用 `Search`、`KeywordSearch`、`HybridSearch`、`GetDocument`、`GetChunk`、`GetCitation`、`ListDatasets`、`CheckPermission` 和 `BatchCheckPermissions`。gRPC 使用已验证用户会话和具体 RPC 权限。角色还需 `ai.knowledge.read`，稠密检索及重排需 `ai.model.use`，数据集和资源 ACL 应按用途授予 `retrieve` 或 `read`。
- 管理员需拥有索引管理操作 `ai.knowledge.index.manage`、具体 RPC 权限及相应数据集访问权。在 AI 设置页面加载索引状态，查看生效、构建中和上一代次。REST 管理接口包括 `GET /v1/knowledge/indexes`、`GET /v1/knowledge/indexes/{source_id}/{dataset_id}/status` 和 `POST /v1/knowledge/datasets/{dataset_id}/reindex`，重建请求体指定 `source_id`。
- 更换模型或切片参数后，在后台保存设置后提交重建。Worker 在新的 Collection 中按已授权当前资源构建，完成覆盖校验才切换权威路由。取消构建提交 `cancel: true`，上一 Profile 重建提交 `rollback: true`。上一 Profile 的模型及版本必须仍然有效且获批。旧发布范围和源授权在整个切换期间仍会检查。
- 每个范围的资源和查询点数受配置上限约束。超过上限会返回错误。已停用或移出设置的范围停止检索。该范围的远端数据清理由部署运维处理。模型、MinIO 或 Qdrant 的真实连通性与 V01–V16 验收留待联调。

切片记录在数据库中，正文在 P05 的私有对象中。检索通过发布版本和实时权限复核后按字节区间读取片段。查询词、正文、标题和原始 ACL 不写入向量库 Payload。
