# P10 安全验收、部署与恢复

依据开发路线图 P10 和设计 V4 第 29、38–40 章。交付后端生产部署 Compose、监控配置、验收记录模板，以及部署、恢复和回滚手册。现阶段检查代码构建与配置结构。安全用例、压测、真实备份与恢复演练按当前要求保留为待执行。

- Compose 使用部署方提供并锁定的镜像，接入现有 PostgreSQL 和 Redis。MinIO 和 Qdrant 使用私有网络和持久卷，API 入口仅转发业务路由。运行时 AI 配置继续在管理后台校验后保存到数据库，连接凭据和镜像引用由部署环境提供。
- Prometheus 和 OpenTelemetry 扩展现有观测能力。使用固定操作、状态和原因枚举。指标和新增 Span 不写入用户、来源、文件、工具参数、凭据或正文。指标在内部采集。
- 恢复先隔离业务服务和 Worker，再恢复关系库及对象并核对备份时点，补齐最新 ACL、撤权和 Tombstone。索引按最新权威状态重建或核验。以实际安全验收、RPO/RTO 和审批记录作为私有 RAG 上线门槛。

## 部署

`deploy/compose.yaml` 是单机部署基线。只发布业务入口，依赖 PostgreSQL、Redis 和宿主机或外部 HTTPS 代理。数据库、Redis、MinIO、Qdrant、Prometheus、OTLP 和内部 gRPC 都通过私网访问。多副本、异地备份和多故障域由部署平台配置。

1. 为 API、Nginx、MinIO、Qdrant、Prometheus、Collector 选择经过组织批准的镜像。通过 `TEMPERATE_{API,NGINX,MINIO,QDRANT,PROMETHEUS,OTEL}_IMAGE` 提供具体镜像引用，生产按 digest 固定。API 镜像可用本仓库 Dockerfile 构建，使用 `TEMPERATE_GO_IMAGE` 和 `TEMPERATE_RUNTIME_IMAGE` 构建参数固定基镜像。
2. 在受管目录准备 `TEMPERATE_CONFIG_FILE` 及 `TEMPERATE_API_ENV_FILE`。容器 UID 65532 须可读取挂载的配置文件。API 监听 `0.0.0.0:8000`，gRPC 监听内部地址。启用 `data.api.auth`，配置 JWT 签名和前端实际 HTTPS Origin，并将 `server.http.public_url` 设置为 API 的外部 HTTPS 地址。启用 `data.api.metrics`，保持 `metrics_path: /metrics`。`tracing_endpoint: otel-collector:4318` 用于同机私网 Collector，远端可用完整 HTTPS OTLP traces URL。
3. `TEMPERATE_DEPENDENCY_NETWORK` 指向现有数据库和 Redis 的专用网络。配置 PostgreSQL 主库、生产连接加密及 Redis 访问控制。权限和撤权检查使用主库。数据库 schema 迁移先在隔离环境验证，从单个受控实例执行，其他实例关闭自动迁移。提供 `TEMPERATE_INGRESS_BIND`，通常是宿主机回环地址和指定端口，由 HTTPS 代理转发。代理对 SSE 禁用缓存，并保留 WebSocket 升级和现有 CORS 行为。
4. 将 MinIO 和 Qdrant 管理凭据分别注入 `TEMPERATE_MINIO_ENV_FILE`、`TEMPERATE_QDRANT_ENV_FILE`。建立私有桶，为应用创建单独的桶级账号，为 Qdrant 配置 API key。在「AI 设置」保存实际对象库、向量库和模型配置及应用凭据，校验成功并保存后即时生效。存储服务跨主机时配置受信任 TLS。
5. `TEMPERATE_OTEL_CONFIG` 指向经过审核的 Collector 文件，可基于 `deploy/otel-collector.example.yaml`。`TEMPERATE_TRACING_BACKEND` 是 TLS 的 OTLP gRPC 目标。`TEMPERATE_PROMETHEUS_RETENTION` 由数据保留和容量目标确定。服务器只让 Prometheus 在内部采集 `/metrics`，告警通知由部署方配置。
6. 在宿主机或平台层对应用与 Collector 的所有网络实施出站目标限制。只允许已批准的模型、MCP、源系统、遥测，以及指定 DB/Redis/存储和 DNS。保持服务端出站策略有效。Compose 的私网和端口隔离用于限定可访问面，跨网络的目的地址限制由宿主机或平台执行。
7. AI 功能保持关闭，按源登记身份、数据集、服务账号和审批过的模型策略。从管理员和普通用户分别核对可见范围。验收和审批完成后，再逐来源开放私有检索。

先检查 Compose 的配置形状，再启动指定环境。

```sh
docker compose --env-file "$DEPLOY_ENV" -f deploy/compose.yaml config --quiet
docker compose --env-file "$DEPLOY_ENV" -f deploy/compose.yaml up -d
```

在隔离运维网络访问 Prometheus；应用启动应无 schema、密钥或配置解析错误。应用部署、运行时配置更改和网络策略修改分别留证。[Docker Compose 配置参考](https://docs.docker.com/reference/cli/docker/compose/config/)

## 监控与排查

- `temperate_ai_operation_duration_seconds` 覆盖检索、权威复核、索引协调、入库处理和连接器同步。规则生成按操作聚合的 p95/p99。成功完成权限检查和授权允许是独立信号。
- `temperate_ai_events_total` 记录授权判定、模型外发判定、入库和运行结果。发现 `source_authorization` 的 `unavailable` 时检查权限提供方、身份域及最新的策略版本。发现 `stale` 时核对来源安全版本和索引发布状态。
- `temperate_ai_ingestion_queue_wait_seconds` 记录任务自达到可领取时间到实际领取的延迟。无任务被领取时结合目标健康状态和入库任务列表判断停滞。`temperate_ai_reported_tokens_total` 按输入和输出累计已提交且由模型报告的用量。
- 通过审计、知识库存和连接器状态检查受影响数据集。检查 Qdrant/MinIO/数据库容量、索引点数、孤儿点、队列积压和源端延迟时，使用组件侧私有监控与验收记录。负载下的召回、撤权传播和恢复指标由对应演练生成。
- 部署失败时先检查挂载、镜像入口、DB 迁移、端口和密钥可读性，避免在工单中记录凭据、正文、向量或完整 ACL。Trace 上报失败时检查 Collector 私网端口、上游 TLS 和采样策略。[Collector 配置参考](https://opentelemetry.io/docs/collector/configuration/)

## 备份和隔离恢复

### 生成一份可恢复备份

1. 记录 UTC 时点、镜像 digest、schema 迁移位置、数据库备份位置和 WAL 范围。协调写入和 Worker，取得同一恢复点的对象清单、Qdrant generation、分片/节点快照及 Connector checkpoint。持续接收源端事件时，确保快照之后的可信事件能够从源端重放。
2. 使用既有受管 PostgreSQL PITR/WAL 流程。隔离演练也可把 `pg_dump --format=custom --file="$BACKUP_DIR/temperate.dump" "$BACKUP_DB"` 生成的归档恢复到新库。连接配置和凭据由维护环境提供，保存角色恢复流程及备份校验值。 [PostgreSQL 备份](https://www.postgresql.org/docs/current/backup.html)
3. 备份 MinIO 对象、版本和删除标记，以及桶加密密钥、复制配置和必要策略。抽样校验对象 ID、版本与内容摘要。验证备份覆盖数据库当前发布版本引用的对象。使用支持对象版本与删除标记的备份机制。
4. 使用已锁定的 Qdrant 版本为每个有效 Collection 创建快照，登记节点、集合、generation、Embedding Profile、维度和快照摘要。归档数据库中的活动路由。加密保存备份，与凭据密钥环分别管理并验证都可恢复。 [Qdrant 快照](https://qdrant.tech/documentation/operations/snapshots/)

### 恢复演练和正式恢复

1. 关闭生产入口并停止应用实例和 Worker。恢复到独立数据库、MinIO 桶及 Qdrant 实例。保留原环境用于比对。Compose 仅启动基础组件和必要的隔离维护实例，应用用 `TEMPERATE_AI_RECOVERY=true` 启动。此开关使进程中的 AI 总开关关闭，避免恢复的旧数据库设置启动 Worker。
2. 按备份记录恢复数据库与对象。归档演练使用 `pg_restore --exit-on-error --single-transaction --dbname="$RESTORE_DB" "$BACKUP_DIR/temperate.dump"`，目标是新建空库。核对版本、密钥和主库读写链路。隔离恢复应保留原对象库协议、逻辑主机与端口、桶名及区域。用隔离 DNS 把逻辑地址指向恢复实例，并确认出站规则只允许恢复实例。应用以这些字段计算存储身份，直接换名会使已发布对象无法通过校验。使用隔离的缓存空间，检查恢复时点之后的账号停用和身份撤销，撤销快照恢复的旧会话及过期凭据。
3. 在隔离的运维入口，通过标准设置接口保存维护配置。在确认聊天、Agent、检索及未审核的外部连接器关闭后，按需解除维护实例的恢复开关以启用 ACL 对账与入库。以当前权威源或保留的事件流补齐到最新 checkpoint。复核本地 ACL 更新、来源权限、外部身份撤销、变更事件版本、资源代次和 Tombstone。通过原有入库、修改和撤权接口处理，保持历史删除资源阻断。本地 ACL 以后续主库 WAL/PITR 或已保存的权威变更记录为准，审计操作摘要不能用于恢复规则内容。若事件缺口无法填补，保持受影响数据集关闭。
4. 优先按已对账的数据库和对象数据，通过标准 Reindex 新建索引代次。仅在隔离环境启用检索以运行索引 Worker，等待新代发布。旧代次的数据库发布记录可能仍在库中，空向量库不能视为已重建。如果使用 Qdrant 快照，仅在隔离实例恢复，核对 Collection、Profile、维度、当前内容和 ACL 版本、索引 generation 和资源安全版本。执行标准 Reindex 和发布复核。恢复后先验证历史删除资源、撤权资源、附件和旧向量均无法检索，再对采样的现有授权资源验证正常功能。
5. 以事故时点和最新一致恢复点计算实际 RPO。记录从隔离开始到审批通过并恢复业务的 RTO。记录版本、哈希、来源 checkpoint、审核人与证据位置。身份、ACL 或 Tombstone 的新鲜度无法证明时保持隔离。

## 回滚

- 应用回滚使用已审批的镜像 digest 和兼容 schema。先关闭受影响功能并停止 Worker，再回滚应用镜像。保留部署中已经写入的权限、事件和删除状态。
- 索引回滚从「知识管理 → 知识索引」按上一 Profile 发起重建，关注当前活动和构建代次。切换前完成最新 ACL 和版本复核。对向量库或 DB 的灾难性恢复走上述隔离流程。
- 运行设置回退在「AI 设置」重新保存经审批的配置。文件 ACL 和源端权限改动继续使用各自标准接口，审计保留撤权记录。

## 路线图验收记录

下列执行项当前均为 **待执行**。每次验收记录镜像、schema、来源和隔离环境编号、时间、操作者、预期、实际结果及受限的证据位置。建议给每个适用用例单独登记 `待执行 / 通过 / 失败 / 不适用`，不适用需由审批人确认。使用合成或批准的脱敏数据。

- **P10-01/02** 对应 V3 A01–A08、I03–I04、V4 V02–V04、V08–V09、V16。验证用户与机器身份、来源和租户隔离、资料及引用权限、候选和数量可见性。记录允许与拒绝的对照及权威版本。
- **P10-03** 对应 V3 I01–I10、C01–C05、V4 V05–V07、V12、V14。记录入库幂等、发布权限、并发撤权、旧事件、重复和部分失败，核对权威状态及后续读取结果。
- **P10-04/05** 对应 V3 M03、A05/A08、S02。验证历史、会话、摘要和缓存权限继承，验证工具审批、参数范围和隔离。以用户输出和网关审计结果记录隔离证据。
- **P10-06** 对应 V3 M01–M02、S01–S02、V4 V10、V14、V16。验证全部模型类型的分级与网络边界，对照审批记录与受控网络审计。
- **P10-07/08** 对应 V4 V01、V07–V08、V11、V15。测量迁移与回滚期间权限一致性、真实权限基数下的 p95/p99、吞吐、授权语料 Recall@K、MRR/NDCG 和引用准确率。
- **P10-09/10** 部署与监控文件已交付。实际网络、采集、告警、私网监听和 SSE 仍需在目标部署验证。
- **P10-11/12** 对应 V4 V12–V13。对数据库、对象和索引执行隔离恢复并记录实际 RPO/RTO，核对 ACL、身份撤销和 Tombstone。
- **P10-13** 此文档覆盖部署、回滚和排查手册。将环境持有者、审批人、RPO/RTO 目标、源端事件保留时长及紧急变更联系人填入实际运维记录。

全部适用用例通过、越权披露为零、容量与恢复实测达到项目目标，且业务、平台与安全审批齐全后，才开放真实私有 RAG。

## 外部系统配置的保存验证

AI 设置支持仅验证请求。服务端按最终生效的字段和凭据验证新建、变更及重新启用的外部连接。验证失败时保留数据库原设置。正式保存再次执行相同验证，并在写入前比较当前数据库快照，避免并发修改后沿用旧凭据或旧配置。

验证复用各集成的网络白名单与正式客户端。对象库核对指定桶，向量库读取集合目录，MCP 读取工具清单，连接器读取限定变更页。无法使用真实用户身份的授权和令牌代理端点使用经过认证的只读连通检查。验证过程不执行工具和写入外部数据。未修改的连接以及关闭集成的操作可正常保存。

模型中心的新增、连接相关编辑和密钥轮换也先验证候选配置。模型探测只发送固定测试数据，使用现有出站约束。修改已登记模型的地址时，可在同一请求中提交新凭据，需具有轮换权限。模型出站地址白名单自身是基础策略，具体模型连接由模型中心验证。

HTTP 验证与保存可使用挂载配置的 `server.http.external_settings_timeout`，为连接验证提供独立于普通请求的时限。调用方需预留相应等待时间。授权回调及连接器代理需要在配置的路径上支持带相同 Bearer 凭据的 `HEAD` 检查，仅在凭据有效时响应 2xx。此检查覆盖连通性和凭据，源端文件权限与实际用户委托仍走正常授权流程。
