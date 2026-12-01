# Kratos 项目模板

在「用户管理」为账号设置个人每日 Agent Token 总额度，留空时使用 AI 设置的全局默认值。[Agent 运行配置](docs/temperate-agent-p07.md)

网页搜索的审批卡片展示最终发出的搜索词。模型改写搜索词时，若本轮用户原文符合搜索长度限制，则使用原文。

本机 Ollama 支持回环地址。模型白名单需选择隔离区、允许 HTTP，并填写显式端口和单地址 CIDR。[模型中心配置](docs/temperate-agent-p02.md)

在后端仓库运行 `./scripts/stop-backend.sh --list` 查看本地后端进程，去掉 `--list` 即可强制关闭。[本地关闭说明](docs/stop-local-backend.md)

在外部来源登记并启用网页搜索使用的本地来源和数据集，再验证网页搜索配置并在 Agent 中绑定同一对 ID。关闭网页搜索后可以清除密钥。配置、Agent 绑定和审批流程见 [网页搜索说明](docs/temperate-agent-web-search.md)。

AI Agent 基础工程由 Wire 初始化四个中心。AI 总开关默认关闭。P01–P08 的运行配置在「AI 设置」保存至数据库，校验通过后即时应用，其他副本按配置间隔刷新。[P01 基础工程](docs/temperate-agent-p01.md) · [AI 配置热加载](docs/temperate-agent-ai-reload.md)

模型中心支持模型配置、凭据加密与轮换、分级审批、分类默认模型及能力检测。启用前应用 Ent 表结构并配置出站规则和密钥环。HTTP 模型能力检测使用 `server.http.external_settings_timeout`。本地 VS Code 调试需从 Git 忽略的 `.env` 加载凭据加密密钥。[P02 接口与部署配置](docs/temperate-agent-p02.md)

Agent 对话支持鉴权流式响应、本人历史、模型切换、取消和 Token 用量。启用前应用会话表结构，并为 LLM 批准内部数据。[P03 接口与部署配置](docs/temperate-agent-p03.md)

权限中心提供外部身份审核、数据集与资源 ACL、源端实时判定和一次性工具授权。应用 Ent 表结构后可启用 `ai.authorization.enabled`。[P04 配置示例、角色授权与 Provider 协议](docs/temperate-agent-p04.md#服务配置)

知识入库支持标准 HTTP 与 gRPC 接口、ACL 和身份同步、Outbox 任务及私有 MinIO，处理完成的资源进入待索引状态。[P05 配置与接口](docs/temperate-agent-p05.md)

知识检索使用 Qdrant、稠密与稀疏双路过滤和权威发布复核，并通过内部 gRPC 提供检索与授权读取。[P06 配置与接口](docs/temperate-agent-p06.md)

Agent 支持模型、数据集和工具绑定、权限复核、授权引用、MCP 单次审批和运行配额。[P07 运行配置](docs/temperate-agent-p07.md)

外部来源支持通用 REST 和 Confluence Cloud、签名 Webhook、增量轮询、委托身份与原生文件权限复核。[P08 接入说明](docs/temperate-agent-p08.md)

[English](README.md) | 简体中文

这是一个用于创建 Kratos 服务的项目模板，内置 HTTP 和 gRPC 传输、protobuf
优先的 API、Wire 依赖注入、OpenAPI 生成，以及一个小型 CRUD 示例。

可以将本仓库作为新服务的起点。内置示例资源仅用于展示 API 形态、分层、
代码生成和测试方式。创建真实项目时，请替换为自己的领域模型。

## 相关仓库

- 前端: https://github.com/wuyuetianjian/front_vite_ant_temperate.git

## 创建新项目

1. 从该模板复制或生成一个新仓库。
2. 更新 Go 模块路径：

```bash
go mod edit -module github.com/your-org/your-service
```

3. 替换所有引用模板模块的 import 路径。
4. 重命名命令、服务元数据和示例 API 包，使其匹配你的服务。
5. 将示例 CRUD 资源替换为你的资源。
6. 重新生成代码并验证项目：

```bash
make all
go test ./...
```

## 内置内容

- Kratos HTTP 和 gRPC 服务端配置。
- Protobuf API 定义和生成的 Go 代码。
- OpenAPI 生成。
- 基于 Wire 的依赖注入。
- 分层的 `service`、`biz` 和 `data` 包。
- 示例资源的轻量级内存仓库。
- service 层单元测试。
- 服务端流式和双向流式示例。

## 项目结构

```text
api/                  Protobuf API 和生成绑定
cmd/                  应用入口
configs/              本地配置
internal/server/      HTTP 和 gRPC 服务端构造
internal/service/     面向传输层的服务方法
internal/biz/         Usecase、实体、错误、仓库接口
internal/data/        仓库实现
third_party/          Protobuf 依赖
openapi.yaml          生成的 OpenAPI 文档
```

## API 模板实践

示例 CRUD API 展示了 Kratos 项目的常见约定：

- 面向资源的方法：create、get、list、update、delete。
- 使用 `google.api.http` 标注 HTTP 路由。
- 使用 `google.api.field_behavior` 标注必填字段。
- List 请求包含 `page_size`、`page_token`、`filter` 和 `order_by`。
- 使用 `go.einride.tech/aip/pagination` 处理分页。
- 使用 `google.protobuf.FieldMask` 和 `fieldmask.Update` 处理部分更新。
- 定义单向和双向流式 RPC。

内存数据层刻意保持简单。它展示了数据在各层之间的流转，但没有实现完整的
查询引擎。真实仓库可以在 SQL、Ent 或其他存储层中应用解析后的过滤和排序。

## 用户偏好 API

已登录用户可以通过 `PUT /v1/auth/me/theme` 保存后台界面主题偏好。
`theme_preset`、`theme_mode` 和可选的 `theme_config` 会存到用户记录中，
并在 `GET /v1/auth/me` 返回。

系统设置（`/v1/settings`）同时支持 `local_auth_enabled`（默认 `true`），由公开接口
`GET /v1/sso/providers/public` 下发并在 `POST /v1/auth/login` 强制校验：关闭后拒绝非管理员的本地密码登录，但保留 LDAP 登录与管理员应急登录。会话列表接口 `GET /v1/sessions` 支持按 `username` 与 `status`（`active` / `kicked`）服务端过滤。

## 组织架构 API

后端通过 `/v1/organizations` 管理组织单元。系统启动时会初始化受保护的根组织；
历史用户和未指定组织的新建用户都会默认归属到根组织。

用户支持一个主组织归属。管理员可以通过 `/v1/users/{user_id}/role-scopes`
为用户授予指定组织范围内的角色权限，授权范围可包含下级组织。组织为根组织、存在
子组织、当前组织或下级组织仍有用户，或仍有关联的组织范围授权时，不允许删除。

拥有全局部门授权管理权限的管理员可通过
`/v1/organizations/{organization_unit_id}/role-grants` 为部门授予现有角色。
成员获得部门范围内的用户和组织读取权限，可选择覆盖下级部门。人员调动和撤销授权在后续请求中生效。
删除部门或角色前需撤销其直接授权。Ent 自动迁移会创建部门授权表，关闭自动迁移的环境需在启动前应用新版数据库结构。

使用外部系统维护组织架构时，在系统设置中启用**组织架构由外部系统管理**。
启用后，页面和 API 都禁止修改整棵组织树及手动调整人员归属。
仍可创建使用默认组织的本地账号，也可配置部门角色授权。现有部署默认使用本地管理。

组织单元可通过 `leader_user_id` 设置部门负责人。用户可通过 `manager_user_id`
单独设置直属上级。API 响应会返回显式直属上级和最终上级领导：显式直属上级优先；
普通成员默认使用本部门负责人；如果用户本人是部门负责人，则使用最近的上级部门负责人。

## 开发命令

安装生成器：

```bash
make init
```

重新生成 API 绑定和 OpenAPI：

```bash
make api
```

重新生成配置 protobuf：

```bash
make config
```

运行全部生成步骤、Wire 和模块清理：

```bash
make all
```

构建：

```bash
make build
```

测试：

```bash
go test ./...
```

## 本地运行

```bash
go run ./cmd/temperate -conf ./configs
```

Polaris 配置或注册中心支持通过 `polaris` build tag 编译，因为 Polaris 和
etcd 目前会注册相同 `auth.proto` 文件名的不同 protobuf 描述符。仅在部署
需要 Polaris 时使用该命令：

```bash
go run -tags polaris ./cmd/temperate -conf ./configs
```

默认本地端口在 `configs/config.yaml` 中配置：

- HTTP: `0.0.0.0:8000`
- gRPC: `0.0.0.0:9000`

## 运行时功能

运行时中间件由 `configs/config.yaml` 中的 `data.api` 控制。

应用配置分两阶段加载。通过 `-conf` 传入的本地文件或目录始终会作为引导
配置先加载。随后顶层 `config` 配置决定是否合并环境变量和远程配置源：

```yaml
config:
  env:
    enabled: true
    prefix: KRATOS_
  remote:
    enabled: false
    driver: etcd
    endpoints:
      - 127.0.0.1:2379
    path: /temperate/config.yaml
  watch:
    enabled: false
    keys:
      - server
      - data
      - registry
```

配置组件支持本地文件、环境变量，以及远程驱动 `apollo`、`consul`、`etcd`、
`kubernetes`、`nacos` 和 `polaris`。Kratos v3 没有发布官方
`config/etcd/v3` 包，因此该模板在 `internal/configsource` 中提供了一个
小型 etcd 配置源适配器。

环境变量：

```yaml
config:
  env:
    enabled: true
    prefix: KRATOS_
```

例如，`KRATOS_SERVER_HTTP_ADDR=127.0.0.1:8000` 会在去掉 `KRATOS_` 前缀后读取。
Kratos 配置占位符，例如 `${PORT:8000}`，也会在配置加载时解析。

Apollo：

```yaml
config:
  remote:
    enabled: true
    driver: apollo
    endpoints:
      - http://127.0.0.1:8080
    app_id: temperate
    cluster: default
    namespace: application.yaml
    secret: ""
```

Consul：

```yaml
config:
  remote:
    enabled: true
    driver: consul
    endpoints:
      - 127.0.0.1:8500
    path: app/temperate/configs/
    token: ""
```

Etcd：

```yaml
config:
  remote:
    enabled: true
    driver: etcd
    endpoints:
      - 127.0.0.1:2379
    path: /temperate/config.yaml
    username: ""
    password: ""
    timeout_seconds: 10
```

Kubernetes：

```yaml
config:
  remote:
    enabled: true
    driver: kubernetes
    namespace: default
    kubeconfig: ""
    master: ""
    label_selector: app=temperate
    field_selector: ""
```

Nacos：

```yaml
config:
  remote:
    enabled: true
    driver: nacos
    endpoints:
      - 127.0.0.1:8848
    namespace: public
    group: DEFAULT_GROUP
    data_id: config.yaml
    username: nacos
    password: nacos
    context_path: /nacos
```

Polaris：

```yaml
config:
  remote:
    enabled: true
    driver: polaris
    endpoints:
      - 127.0.0.1:8091
    namespace: default
    file_group: temperate
    file_name: config.yaml
```

Polaris 配置支持需要使用 `-tags polaris` 构建。

当 `config.watch.enabled` 为 true 时，会监听配置的 key 并记录变更日志。
模板不会在配置变更时重建已创建的 server、registrar 或 exporter；可以将
watch 回调用作运行时可调业务行为的集成点。

Ent 数据库访问从 `data.database` 初始化。Ent schema 和生成代码位于
`internal/data/ent`，长期存活的 Ent client 由 `internal/data.Data` 持有。

```yaml
data:
  database:
    driver: mysql
    source: root:root@tcp(127.0.0.1:3306)/test?parseTime=True&loc=Local
    read_sources:
      - root:root@tcp(127.0.0.1:3306)/test?parseTime=True&loc=Local
    max_idle_conns: 10
    max_open_conns: 100
    conn_max_lifetime: 3600s
    debug: false
    auto_migrate: false
```

支持的数据库驱动包括 `mysql`、`postgres`、`postgresql` 和 `pgsql`。写仓库
应使用 `Data.WriteEnt`，读仓库应使用 `Data.ReadEnt`。如果 `read_sources`
为空，读 client 会复用写 client，因此单数据库部署无需额外配置。如果提供
多个读 DSN，默认 client 会使用第一个；如果服务需要按请求进行读负载均衡，
可以添加仓库级或 data 级选择器。

PostgreSQL 示例：

```yaml
data:
  database:
    driver: postgres
    source: postgres://postgres:postgres@127.0.0.1:5432/temperate?sslmode=disable
    read_sources:
      - postgres://postgres:postgres@127.0.0.1:5433/temperate?sslmode=disable
```

Ent 生成：

```bash
go generate ./internal/data/ent
```

模板包含一个最小的 `Template` schema，仅用于在添加真实资源前保持 Ent 生成
可用。请将其替换为服务自己的 schema，放在 `internal/data/ent/schema` 下。
只有在服务允许创建或变更数据库表的环境中才应设置 `auto_migrate: true`。

JWT 认证可同时为 HTTP 和 gRPC 入口启用：

```yaml
data:
  api:
    auth: true
    signing_method: HS512
    jwt_key: testKey
    jwt_ttl: 3600s
```

支持的签名方法包括 `HS256`、`HS384` 和 `HS512`。空的 `signing_method`
默认使用 `HS512`。请在模板或本地开发以外替换示例 `jwt_key`，不要提交真实
凭据。Duration 配置字段使用 protobuf JSON duration 语法，例如 `3600s`
表示一小时。`jwt_ttl` 控制已签发用户 token 的有效期，省略时默认一小时。
通过 `GET /health` 暴露的 `Health` RPC 会排除认证，以便无 token 的
readiness 和 liveness 检查能够运行。认证白名单刻意保持为代码级，而不是
配置级；如需暴露更多免认证操作，请更新 `internal/server/auth.go` 中的
`authAllowlist`。

被禁用用户在本地、LDAP、OIDC 和 SAML 登录时都会被拒绝。浏览器 SSO 回调会把
被禁用账号跳转到 `/403?reason=disabled`；其他已登录但权限不足的场景可复用
`/403` 页面并显示默认的权限不足原因。

LDAP 认证复用同一个 `POST /v1/auth/login` 用户名密码流程。后端会先检查
本地用户；如果用户不存在或本地密码校验失败，再尝试已启用的 LDAP provider。
LDAP provider 不会作为公开的浏览器跳转登录按钮返回。

LDAP SSO provider 设置可在保存前通过 `POST /v1/sso/providers/test` 测试，
使用尚未保存的表单配置和测试账号密码。测试不会持久化 provider，也不会创建
或更新用户。OAuth、OIDC 和 SAML provider 通过正常的浏览器跳转登录流程验证，
不支持在配置页直接用用户名密码测试。

OIDC 与 SAML 都复用 `GET /v1/sso/login/{id}` 和 `/v1/sso/callback/{id}`，
登录处理器按 provider `type` 分派。SAML 2.0（`type=saml2`）登录端点会构造
签名后的 `AuthnRequest`，回调端点消费 IdP 返回的 `SAMLResponse`，用配置的
IdP 证书验签后 upsert 一个 `saml2` 来源用户。需要配置 `idp_entity_id`、
`idp_sso_url`、`idp_certificate`、`sp_entity_id`（必须等于 IdP 侧的 client
id）；当 IdP 要求请求签名时（Keycloak 默认要求），还需 `sign_request=true`
以及成对的 `sp_private_key`/`sp_certificate`，且该证书要注册到 IdP client 的
签名密钥中。`POST /v1/sso/saml/keypair` 可生成自签名 SP 密钥对（SSO 管理页上
是「生成 SP 证书」按钮）。完整字段说明、请求签名、RelayState 编码、ACS 一致性
与 Keycloak 配置见 [docs/sso-saml-design.md](docs/sso-saml-design.md)。

当前后端使用不同域名且前端不代理后端时，需要配置后端公开域名和可信前端域名：

```yaml
server:
  http:
    public_url: http://localhost:8000
    allowed_origins:
      - http://localhost:5173
```

`public_url` 是浏览器可访问的后端 origin，用于生成 OIDC/SAML 回调和 SLO 地址；
`allowed_origins` 是精确的前端 origin 白名单，用于 CORS 和 SSO 登录后跳转校验。
前端应把 `API_BASE_URL`/`VITE_API_BASE_URL` 设置为后端 `public_url`。IdP 的
Redirect URI 配后端回调，例如 `http://localhost:8000/v1/sso/callback/*`；
登录后跳转和 post logout redirect URI 仍配置前端页面，例如 `http://localhost:5173/*`。

SSO 用户会在 `User` 上记录**邮箱**：SAML 读取 `user_attr_email` 属性（默认
`email`，需 IdP 配属性 mapper），OIDC 读取 `email` claim。本地**用户名**默认
取断言 NameID（Keycloak 默认 NameID 即用户名）；只有想改用某个属性/claim（如
`email`）时才设置 `user_attr_username`。

**单点登出（SLO）：** `POST /v1/auth/logout` 对 SSO 会话返回 `sso_logout_url`，
浏览器跳转过去以同时注销 IdP 会话。OIDC 用 discovery 的 `end_session_endpoint`；
SAML 发送查询串签名的 `LogoutRequest`，IdP 把 `LogoutResponse` POST 回
`/v1/sso/slo/{id}`，再跳回应用。每个会话存了 provider id 和（SAML）构建登出
请求所需的 NameID。需在 Keycloak client 配置 *Valid post logout redirect URIs*
（OIDC）或 *Logout Service URL*（SAML）。

管理员可通过 `DELETE /v1/users/{user_id}/auth-sources/{source}` 删除用户的单个
源认证（最后一个源不可删除）。

**把 SP 证书导入 Keycloak（SAML 请求签名）。** 当 IdP 要求签名请求时，Keycloak
需要持有 SP 的公钥证书来验签。复制 provider 的 *SP Certificate* 值（含
`BEGIN/END CERTIFICATE` 头尾的 PEM，**切勿导入私钥**），然后在 Keycloak 管理台：
**Clients → 你的 SAML client → Keys → Signing keys**，确认 *Client signature
required* 为 ON，点 **Import key**，Archive format 选 **Certificate PEM**，
粘贴证书并导入。同时把 *Signature Algorithm* 设为 `RSA_SHA256`；登出场景还需
开启 *Sign documents*。每次「生成 SP 证书」都会作废旧证书，需要重新导入新证书。

用户记录仍保留内部 `source` 和 `auth_sources` 值（如 `local`、`ldap`、`oidc`、
`saml2` 等），以便管理接口继续删除或判断单个认证来源。前端会根据已配置的
SSO provider 把这些内部值展示为 provider 名称加协议，例如 `Keycloak (OIDC)`、
`Corporate LDAP (LDAP)` 或 `Local (LOCAL)`。

管理员可以通过 `POST /v1/users/{user_id}/reset-password` 重置本地用户密码。
接口由服务端生成随机密码，只保存 bcrypt 哈希，并在响应中仅返回一次明文密码；
LDAP 用户密码由 LDAP 管理，因此会被拒绝。

`GET /v1/sessions` 返回的在线会话包含 `login_source`。本地密码登录会记录为
`Local (LOCAL)`；SSO 认证登录会记录为配置的 provider 名称加协议，例如
`Keycloak (OIDC)` 或 `Corporate LDAP (LDAP)`。

Prometheus 指标可通过现有 HTTP server 启用和暴露：

```yaml
data:
  api:
    metrics: true
    metrics_path: /metrics
```

启用后，HTTP 和 gRPC 的请求数量和耗时指标会通过 Kratos 的 OpenTelemetry
metrics 中间件采集，并暴露在配置的 HTTP 路径上，例如
`http://localhost:8000/metrics`。

HTTP 和 gRPC 入口均可启用限流：

```yaml
data:
  api:
    ratelimit: true
```

启用后，服务使用 Kratos 默认的 BBR limiter。被 limiter 拒绝的请求会返回
`429 RATELIMIT`。

HTTP 和 gRPC 入口均可全局启用链路追踪：

```yaml
data:
  api:
    tracing: true
    tracing_endpoint: localhost:4318
```

启用后，应用会设置全局 OpenTelemetry tracer provider，传播 W3C trace
context 和 baggage，并将 span 导出到配置的 OTLP HTTP collector endpoint。

服务注册由顶层 `registry` 配置控制：

```yaml
registry:
  enabled: false
  driver: etcd
  endpoints:
    - 127.0.0.1:2379
  namespace: /microservices
```

支持的驱动与 Kratos registry 实现一致：`consul`、`discovery`、`etcd`、
`kubernetes`、`nacos`、`polaris` 和 `zookeeper`。启用后，所选 registrar
会传给 `kratos.New`，应用会随生命周期注册和注销其 HTTP 与 gRPC endpoint。
通用字段包括 `endpoints`、`namespace`、`username`、`password` 和 `token`；
驱动特定字段包括 `group`、`cluster`、`service_token`、`protocol`、
`ttl_seconds`、`kubeconfig`、`context_path`、`region`、`zone`、`env` 和
`host`。

Etcd：

```yaml
registry:
  enabled: true
  driver: etcd
  endpoints:
    - 127.0.0.1:2379
  namespace: /microservices
  username: ""
  password: ""
  ttl_seconds: 15
  timeout_seconds: 10
```

Consul：

```yaml
registry:
  enabled: true
  driver: consul
  endpoints:
    - 127.0.0.1:8500
  token: ""
  datacenter: dc1
  health_check: true
  heartbeat: true
```

Nacos：

```yaml
registry:
  enabled: true
  driver: nacos
  endpoints:
    - 127.0.0.1:8848
  namespace: public
  username: nacos
  password: nacos
  group: DEFAULT_GROUP
  cluster: DEFAULT
  context_path: /nacos
  timeout_seconds: 10
```

Zookeeper：

```yaml
registry:
  enabled: true
  driver: zookeeper
  endpoints:
    - 127.0.0.1:2181
  namespace: /microservices
  username: ""
  password: ""
  timeout_seconds: 10
```

Kubernetes：

```yaml
registry:
  enabled: true
  driver: kubernetes
  namespace: default
  kubeconfig: ""
```

集群内使用时，请保持 `kubeconfig` 为空。Kubernetes registrar 会 patch 当前
Pod 的 labels 和 annotations，因此 service account 需要拥有 patch 配置
命名空间内 pods 的权限。

Polaris：

```yaml
registry:
  enabled: true
  driver: polaris
  endpoints:
    - 127.0.0.1:8091
  namespace: default
  service_token: ""
  protocol: grpc
  weight: 100
  ttl_seconds: 5
  timeout_seconds: 10
  retry_count: 1
  heartbeat: true
```

Polaris registry 支持需要使用 `-tags polaris` 构建。

Discovery：

```yaml
registry:
  enabled: true
  driver: discovery
  endpoints:
    - 127.0.0.1:7171
  region: sh
  zone: sh001
  env: prod
  host: ""
```

如果 `host` 为空，discovery 驱动会回退使用本机 hostname。

## 服务账号

服务账号允许机器、CI 流水线和其他后端服务使用长期有效的 Token 直接调用
API，无需经过交互式登录流程。

### Token 格式

Token 格式为 `svc_<base64url(expiry_8bytes + random_24bytes)>`。解码后的
前 8 字节以大端 int64 格式保存过期时间（Unix 时间戳），0 表示永不过期。
这样服务端可以在不查询数据库的情况下快速拒绝已过期的 Token。

Token 明文不会写入数据库，仅保存其 SHA-256 哈希值（存储在
`auth_service_accounts` 表中）。

### 认证方式

服务账号 Token 通过与用户 JWT 相同的 `Authorization: Bearer <token>` 请求头
发送。Auth 中间件检测到 `svc_` 前缀后，会将请求路由到服务账号校验逻辑，
而不是 JWT 校验逻辑。

服务账号的有效权限由其绑定角色推导得出，使用与用户账号相同的角色继承逻辑。

### 管理 API

| 方法 | 路径 | 说明 |
|------|------|------|
| `POST` | `/v1/service-accounts` | 创建服务账号并返回 Token（仅显示一次） |
| `GET` | `/v1/service-accounts` | 列出所有服务账号 |
| `GET` | `/v1/service-accounts/{id}` | 查询单个服务账号 |
| `PATCH` | `/v1/service-accounts/{id}` | 更新描述、禁用状态或角色 |
| `DELETE` | `/v1/service-accounts/{id}` | 删除服务账号 |
| `POST` | `/v1/service-accounts/{id}/regenerate-token` | 轮换 Token |

完整 Token 值**仅在** `CreateServiceAccount` 和
`RegenerateServiceAccountToken` 的响应中返回。后续查询仅返回 Token 前缀
用于展示。

所有创建、删除和重新生成操作均会以资源类型 `service_account` 记录到审计日志中。

## 审计日志

所有变更类操作（创建、更新、删除、登录、退出、踢出、2FA
绑定/启用/关闭/管理员重置、令牌重置）都会记录为 `AuditLog`，包含操作用户、IP
地址、资源类型和资源名称。审计日志为追加写入；仅清理任务会按配置的保留周期删除旧记录。

新写入的审计详情使用结构化 JSON 载荷。前端审计日志页面会在详情悬浮框中展示字段详情和
before/after 对比。TOTP 密钥、二维码地址和一次性验证码不会写入审计日志。

可通过 `GET /v1/audit-logs` 查询审计日志。可选的 `action` 查询参数支持按操作类型过滤，
例如 `login`、`create`、`update`、`delete`、`kick`、`setup_2fa`、
`enable_2fa`、`disable_2fa`、`admin_reset_2fa`。

## 生产部署与恢复

生产数据库、对象存储、向量库和采集端点走私网。恢复模式暂停 AI 功能与后台 Worker，保留数据库设置。外部系统和模型连接需通过服务端验证后才会保存。查看 [P10 部署、回滚与恢复](docs/temperate-agent-p10.md)。

## Docker

```bash
docker build -t <your-image-name> .
docker run --rm -p 127.0.0.1:8000:8000 \
  -v /path/to/config.yaml:/data/conf/config.yaml:ro \
  <your-image-name>
```
