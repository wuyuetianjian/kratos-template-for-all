# Kratos Project Template

English | [简体中文](README.zh-CN.md)

A project template for creating new Kratos services with HTTP and gRPC
transports, protobuf-first APIs, Wire dependency injection, OpenAPI generation,
and a small CRUD example.

Use this repository as a starting point for a new service. The included sample
resource is only reference code for API shape, layering, code generation, and
testing. Replace it with your own domain model when creating a real project.

## Related Repositories

- Frontend: https://github.com/wuyuetianjian/front_vite_ant_temperate.git

## AI Agent foundation / AI Agent 基础工程

All Agents and their models share the user’s daily token allowance. Set the default in AI Settings or override it in User Management. [Agent runtime settings](docs/temperate-agent-p07.md)

每个账号的所有 Agent 和所用模型共用每日 Token 总额度。可在 AI 设置调整默认额度，在用户管理单独设置个人额度。[Agent 运行配置](docs/temperate-agent-p07.md)

Run `./scripts/stop-backend.sh --list` from the backend repository to list local Temperate listeners. Run it without arguments to force-stop them. [Local shutdown](docs/stop-local-backend.md)

在后端仓库运行 `./scripts/stop-backend.sh --list` 查看本地后端进程，去掉 `--list` 即可强制关闭。[本地关闭说明](docs/stop-local-backend.md)

English — Wire initializes the four AI centers. The AI switch defaults to off. Open **Admin → AI Settings** to save the current runtime configuration for P01–P08 to the database. Validated settings take effect immediately on the instance that saved them. Other replicas pick them up on the configured refresh interval.

中文 — 四个 AI 中心由 Wire 初始化，AI 总开关默认关闭。P01–P08 的运行配置统一在**管理后台 → AI 设置**保存到数据库，校验通过后在处理保存的实例即时生效，其他副本按配置的间隔刷新。

See the P01 interfaces and configuration. [P01 基础工程](docs/temperate-agent-p01.md) · [AI 配置热加载](docs/temperate-agent-ai-reload.md)

## Model Center / 模型中心

A local Ollama endpoint can use a literal loopback IP and explicit port with an isolated HTTP allowlist entry and a single-host CIDR. [Model Center setup](docs/temperate-agent-p02.md)

本机 Ollama 支持回环地址。模型白名单需选择隔离区、允许 HTTP，并填写显式端口和单地址 CIDR。[模型中心配置](docs/temperate-agent-p02.md)

English — Model Center manages LLM, Embedding and Rerank configurations, encrypted credentials, approvals, per-type defaults, and capability checks. Apply the Ent schema and configure the endpoint allowlist and credential key ring before enabling it.

中文 — 模型中心管理大语言模型、向量嵌入与重排模型的配置、加密凭据、审批、分类默认项和能力检测。启用前应用 Ent 表结构，并配置出站端点与凭据密钥环。

HTTP model capability checks use the external settings timeout configured in `server.http.external_settings_timeout`.

HTTP 模型能力检测使用 `server.http.external_settings_timeout` 配置的外部连接验证时限。

For VS Code debugging, load a local credential key from the ignored `.env` file before saving provider secrets.

本地用 VS Code 调试时，先从 Git 忽略的 `.env` 文件加载凭据加密密钥，再保存外部服务的密钥。

[P02 接口与部署配置](docs/temperate-agent-p02.md)

## Agent chat / Agent 对话

English — Agent chat provides authenticated streaming, owned conversation history, model selection, cancellation and provider-reported token usage. Apply the conversation schema and enable `ai.enabled` and `ai.chat.enabled` after approving an LLM for internal data.

中文 — Agent 对话支持鉴权流式响应、本人会话历史、模型切换、停止生成和模型上报的 Token 用量。应用会话表结构并批准可处理内部数据的 LLM 后，启用 `ai.enabled` 和 `ai.chat.enabled`。

[P03 接口与部署配置](docs/temperate-agent-p03.md)

## Authorization Center / 权限中心

English — Authorization Center provides source policy management, verified external identity bindings, dataset and resource ACLs, live source decisions, and one-time tool authorization. Apply the Ent schema before enabling `ai.authorization.enabled`.

中文 — 权限中心提供来源策略管理、外部身份审核、数据集与资源 ACL、源端实时判定和一次性工具授权。应用 Ent 表结构后可启用 `ai.authorization.enabled`。

[P04 配置示例、角色授权与 Provider 协议](docs/temperate-agent-p04.md#服务配置)

## Knowledge Gateway / 知识入库

English — Apply the Ent schema before starting the service. Enable Authorization and Knowledge Ingestion in AI Settings, configure the private MinIO bucket and register source policies. The API accepts inline text and Markdown and reports when content is ready for indexing.

中文 — 启动前应用 Ent 表结构。在「AI 设置」启用权限中心和知识入库，配置私有 MinIO 桶及来源策略。入库 API 接收内联文本和 Markdown，任务处理完成后进入待索引状态。

[P05 部署、配置校验和入库接口](docs/temperate-agent-p05.md)

## Knowledge Retrieval / 知识检索

English — P06 indexes authorized text and Markdown in Qdrant and provides dense, keyword, and hybrid retrieval over internal gRPC. Manage the vector connection, model profile, and index rebuilds in AI Settings.

中文 — P06 将授权后的文本和 Markdown 写入 Qdrant，并通过内部 gRPC 提供稠密、关键词和混合检索。在「AI 设置」配置向量库和模型 Profile，并管理索引重建。

[P06 部署与检索接口](docs/temperate-agent-p06.md)

## Agent Runtime / Agent 运行

English — Configure Agents, bind approved models, datasets and tools, and run authorized knowledge retrieval or approval-gated MCP tools. Configure Agent limits and encrypted MCP credentials in AI Settings.

中文 — 在后台管理 Agent、已批准模型、数据集和工具绑定。Agent 可执行授权知识检索和需审批的 MCP 工具，运行限额和 MCP 凭据由「AI 设置」维护。

[P07 配置、权限和接口](docs/temperate-agent-p07.md)

## Built-in web search / 内置网页搜索

When the model rewrites a search query, the approval uses the current user message if it fits the query limits. The approved text is the text sent to the search service.

模型改写搜索词时，若本轮用户原文符合搜索长度限制，审批卡片会显示原文。批准后发送的就是这段文本。

English — Configure Brave Web Search under **AI Settings → Web search** and bind the configured source and dataset and the built-in `web_search` tool to the Agent. Configuration verification checks that the target is an enabled dataset in an enabled local source. The user reviews the outbound query before it runs. Disable web search before clearing its API key.

中文 — 在「AI 设置 → 网页搜索」验证并保存 Brave 搜索配置，再给 Agent 绑定同一来源和数据集，并为 `web_search` 授权。验证配置会检查目标是否为已启用的本地来源及数据集。用户审批后发送本轮消息中的搜索词，回答可显示网页引用。关闭网页搜索后可以清除密钥。[配置说明](docs/temperate-agent-web-search.md)

## External Sources / 外部来源

English — Configure Generic REST and Confluence Cloud connectors in AI Settings. Connectors use separate content and ACL accounts, durable incremental cursors, authenticated webhooks, and live permission checks.

中文 — 在「AI 设置」配置通用 REST 和 Confluence Cloud。外部来源使用独立的内容与 ACL 同步账号、持久化增量游标、签名 Webhook 和实时权限复核。

[P08 接入、配置与验收说明](docs/temperate-agent-p08.md)

## AI Administration / AI 管理

English — P09 provides an AI workspace, Agent and source management, dataset inventory, local file ACL editing, and personal token usage. Inventory requires a dataset-level `manage_knowledge` grant and the corresponding platform permissions. Audit events use the platform audit permission.

中文 — P09 提供 AI 工作台、Agent 与来源管理、数据集库存、本地文件 ACL 编辑及个人 Token 统计。读取库存需同时具有平台权限和数据集的 `manage_knowledge` 授权。审计沿用平台审计权限。

[P09 权限和接口](docs/temperate-agent-p09.md)

## Production deployment and recovery / 生产部署与恢复

English — P10 includes an isolated Compose deployment, Prometheus and OpenTelemetry configuration, and a recovery mode that disables active AI features while preserving saved settings. External integration and model settings are verified by the backend before persistence.

中文 — P10 提供私网 Compose、Prometheus 与 OpenTelemetry 配置，以及保留数据库设置并关闭 AI 功能的恢复模式。外部系统和模型连接在保存前由后端验证。

[部署、回滚、备份恢复与验收手册](docs/temperate-agent-p10.md)

## Create a New Project

1. Copy or generate a repository from this template.
2. Update the Go module path:

```bash
go mod edit -module github.com/your-org/your-service
```

3. Replace existing import paths that reference this template module.
4. Rename the command, service metadata, and sample API package to match your
   service.
5. Replace the sample CRUD resource with your own resource.
6. Regenerate code and verify the project:

```bash
make all
go test ./...
```

## What Is Included

- Kratos HTTP and gRPC server setup.
- Protobuf API definitions and generated Go code.
- OpenAPI generation.
- Wire-based dependency injection.
- Layered `service`, `biz`, and `data` packages.
- A lightweight in-memory repository for the sample resource.
- Unit tests for the service layer.
- Server-streaming and bidirectional-streaming examples.

## Project Layout

```text
api/                  Protobuf APIs and generated bindings
cmd/                  Application entrypoints
configs/              Local configuration
internal/server/      HTTP and gRPC server construction
internal/service/     Transport-facing service methods
internal/biz/         Usecases, entities, errors, repository interfaces
internal/data/        Repository implementations
third_party/          Protobuf dependencies
openapi.yaml          Generated OpenAPI document
```

## API Template Practices

The sample CRUD API demonstrates common conventions for Kratos projects:

- Resource-oriented methods: create, get, list, update, delete.
- HTTP annotations with `google.api.http`.
- Required fields with `google.api.field_behavior`.
- List requests with `page_size`, `page_token`, `filter`, and `order_by`.
- Pagination with `go.einride.tech/aip/pagination`.
- Partial updates with `google.protobuf.FieldMask` and `fieldmask.Update`.
- Streaming RPC definitions for one-way and bidirectional streams.

The in-memory data layer intentionally stays simple. It demonstrates flow across
layers, but does not implement a full query engine. Real repositories can apply
parsed filters and ordering in SQL, Ent, or another storage layer.

## User Preferences API

Authenticated users can persist their admin UI theme preference with
`PUT /v1/auth/me/theme`. The selected `theme_preset`, `theme_mode`, and optional
`theme_config` are stored on the user and returned by `GET /v1/auth/me`.

System settings (`/v1/settings`) also include `local_auth_enabled` (default `true`),
which is exposed on `GET /v1/sso/providers/public` and enforced in `POST /v1/auth/login`
so disabling local authentication blocks non-admin local password logins while keeping
LDAP and admin emergency access intact. `GET /v1/sessions` supports server-side
`username` and `status` (`active` / `kicked`) filtering.

## Organization Structure API

Organization units are managed under `/v1/organizations`. Startup bootstraps a
protected root organization and assigns existing or newly created users to root
when no organization is provided.

Users have one primary organization. Administrators can grant roles within an
organization scope through `/v1/users/{user_id}/role-scopes`; scoped grants can
include child organizations. An organization cannot be deleted when it is root,
has child organizations, has users in itself or descendants, or still has scoped
role grants.

Administrators with global department grant permissions can assign an existing
role to a department through `/v1/organizations/{organization_unit_id}/role-grants`.
Members inherit the role for organization and user reads within the department,
with optional coverage of subdepartments. Membership changes and revocations
take effect on subsequent requests. Revoke direct grants before deleting the
department or role. The grant table is created by Ent automatic migration.
Deployments with automatic migration disabled must apply the updated schema
before starting this version.

If an external system manages the organization structure, enable **Organization
structure is managed externally** in System Settings. The whole tree and manual
membership changes become read-only in the UI and API. Creating a local account
with the default organization and managing department role grants remain
available. Existing installations use local management until enabled.

Organization units can assign a department leader with `leader_user_id`. Users
can set an optional direct manager with `manager_user_id`. API responses include
the explicit manager and the effective leader: an explicit manager wins first,
otherwise normal members report their department leader, while department
leaders report the nearest ancestor department leader.

## Development Commands

Install generators:

```bash
make init
```

Regenerate API bindings and OpenAPI:

```bash
make api
```

Regenerate config protobufs:

```bash
make config
```

Run all generation steps, Wire, and module cleanup:

```bash
make all
```

Build:

```bash
make build
```

Test:

```bash
go test ./...
```

## Run Locally

```bash
go run ./cmd/temperate -conf ./configs
```

Polaris config or registry support is compiled behind the `polaris` build tag
because Polaris and etcd currently register different protobuf descriptors with
the same `auth.proto` filename. Use this command only when the deployment needs
Polaris:

```bash
go run -tags polaris ./cmd/temperate -conf ./configs
```

Default local ports are configured in `configs/config.yaml`:

- HTTP: `0.0.0.0:8000`
- gRPC: `0.0.0.0:9000`

## Runtime Features

Runtime middleware is controlled from `configs/config.yaml` under `data.api`.

Application configuration is loaded in two phases. The local file or directory
passed by `-conf` is always loaded first as bootstrap configuration. The
top-level `config` block then decides whether environment variables and a remote
configuration source are merged in:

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

The config component supports local files, environment variables, and remote
drivers `apollo`, `consul`, `etcd`, `kubernetes`, `nacos`, and `polaris`.
Kratos v3 does not publish an official `config/etcd/v3` package, so this
template includes a small etcd config source adapter in
`internal/configsource`.

Environment variables:

```yaml
config:
  env:
    enabled: true
    prefix: KRATOS_
```

For example, `KRATOS_SERVER_HTTP_ADDR=127.0.0.1:8000` is read without the
`KRATOS_` prefix. Kratos config placeholders such as `${PORT:8000}` are also
resolved during config loading.

Apollo:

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

Consul:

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

Etcd:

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

Kubernetes:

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

Nacos:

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

Polaris:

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

Polaris config support requires building with `-tags polaris`.

When `config.watch.enabled` is true, configured keys are watched and changes
are logged. The template does not rebuild already-created servers, registrars,
or exporters on config changes; use the watch callback as the integration point
for runtime-adjustable business behavior.

Ent database access is initialized from `data.database`. Ent schema and
generated code live under `internal/data/ent`, and long-lived Ent clients are
owned by `internal/data.Data`.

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

Supported database drivers are `mysql`, `postgres`, `postgresql`, and `pgsql`.
Write repositories should use `Data.WriteEnt`; read repositories should use
`Data.ReadEnt`. If `read_sources` is empty, the read client reuses the write
client, so a single database deployment works without additional configuration.
When multiple read DSNs are provided, the first one is used by the default
client; add a repository-level or data-level selector if the service needs
per-request read load balancing.

PostgreSQL example:

```yaml
data:
  database:
    driver: postgres
    source: postgres://postgres:postgres@127.0.0.1:5432/temperate?sslmode=disable
    read_sources:
      - postgres://postgres:postgres@127.0.0.1:5433/temperate?sslmode=disable
```

Ent generation:

```bash
go generate ./internal/data/ent
```

The template includes a minimal `Template` schema only to keep Ent generation
active before a real resource is added. Replace it with service-owned schemas
under `internal/data/ent/schema`. Set `auto_migrate: true` only in environments
where the service is allowed to create or change database tables.

JWT authentication can be enabled for both HTTP and gRPC entrypoints:

```yaml
data:
  api:
    auth: true
    signing_method: HS512
    jwt_key: testKey
    jwt_ttl: 3600s
```

Supported signing methods are `HS256`, `HS384`, and `HS512`. An empty
`signing_method` defaults to `HS512`. Replace the sample `jwt_key` outside of
template/local development and do not commit real credentials. Duration fields
use protobuf JSON duration syntax, such as `3600s` for one hour. `jwt_ttl`
controls the signed user token lifetime and defaults to one hour when omitted.
The `Health` RPC exposed as `GET /health` is excluded from authentication so
readiness and liveness checks can run without a token. Authentication
allowlisting is intentionally code-level, not configuration-level; update
`authAllowlist` in `internal/server/auth.go` to expose more unauthenticated
operations.

Disabled users are rejected during local, LDAP, OIDC, and SAML login. Browser
SSO callbacks redirect disabled accounts to `/403?reason=disabled`; other
authenticated permission failures can use the same `/403` page with the default
permission-denied reason.

LDAP authentication uses the same `POST /v1/auth/login` username/password flow.
The backend checks the local user first; if the user is missing or the local
password check fails, it tries the enabled LDAP provider. LDAP providers are
not returned as public browser redirect login buttons.

LDAP SSO provider settings can be tested before saving with
`POST /v1/sso/providers/test`, using the unsaved form configuration plus a test
username and password. The test does not persist the provider or upsert a user.
OAuth, OIDC, and SAML providers are validated through their normal browser
redirect login flow instead of direct username/password testing.

OIDC browser login is exposed through:

- `GET /v1/sso/login/{id}?redirect_uri=http://localhost:5173/admin`
- `GET /v1/sso/callback/{id}`

For separate frontend/backend domains, configure the backend HTTP public origin
and trusted frontend origins:

```yaml
server:
  http:
    public_url: http://localhost:8000
    allowed_origins:
      - http://localhost:5173
```

`public_url` is the externally reachable backend origin used for OIDC/SAML
callbacks and SLO URLs. `allowed_origins` is the exact frontend origin allowlist
used for CORS and SSO redirect validation. The frontend should call the backend
directly with `API_BASE_URL`/`VITE_API_BASE_URL` set to `public_url`.

For a local Keycloak realm named `test` at `http://127.0.0.1:8080/`, configure
the provider with `issuer=http://127.0.0.1:8080/realms/test`,
`scopes=openid profile email`, and `user_attr_username=preferred_username`.
Keycloak's Valid redirect URIs should include the backend callback, for example
`http://localhost:8000/v1/sso/callback/*`.
Valid post logout redirect URIs should point to frontend pages, for example
`http://localhost:5173/*`.

SAML 2.0 (`type=saml2`) reuses the same login/callback endpoints. The login
endpoint builds a signed `AuthnRequest` and the callback consumes the IdP's
`SAMLResponse`. Configure `idp_entity_id`, `idp_sso_url`, `idp_certificate`,
`sp_entity_id` (must equal the IdP client id), and — when the IdP requires
signed requests, as Keycloak does by default — `sign_request=true` with a
matching `sp_private_key`/`sp_certificate` pair whose certificate is also
registered on the IdP client's signing keys. `POST /v1/sso/saml/keypair`
generates a self-signed SP key pair for that purpose (exposed as a *Generate SP
Certificate* button on the SSO admin page). See
[docs/sso-saml-design.md](docs/sso-saml-design.md) for the full key reference,
request signing, RelayState encoding, ACS URL consistency, and Keycloak setup.

SSO users capture an **email** on the `User` record: SAML reads the
`user_attr_email` attribute (default `email`, requires an IdP attribute mapper),
OIDC reads the `email` claim. The local **username** defaults to the assertion
NameID (Keycloak's default NameID is the username); set `user_attr_username`
only to override it with a specific attribute/claim such as `email`.

**Single logout (SLO):** `POST /v1/auth/logout` returns `sso_logout_url` for SSO
sessions; the browser is redirected there to also terminate the IdP session.
OIDC uses the discovery `end_session_endpoint`; SAML sends a query-signed
`LogoutRequest` and the IdP posts a `LogoutResponse` back to `/v1/sso/slo/{id}`,
which redirects to the app. Each session stores its provider id and (for SAML)
the NameID needed to build the logout request. Configure the Keycloak client's
*Valid post logout redirect URIs* (OIDC) or *Logout Service URL* (SAML).

Administrators can remove a single auth source from a user with
`DELETE /v1/users/{user_id}/auth-sources/{source}` (the last remaining source
cannot be removed).

**Importing the SP certificate into Keycloak (SAML request signing).** When the
IdP requires signed requests, Keycloak must hold the SP's public certificate to
verify them. Copy the provider's *SP Certificate* value (the PEM including the
`BEGIN/END CERTIFICATE` lines — never the private key), then in the Keycloak
admin console: **Clients → your SAML client → Keys → Signing keys**, ensure
*Client signature required* is ON, click **Import key**, choose archive format
**Certificate PEM**, paste the certificate, and import. Also set *Signature
Algorithm* to `RSA_SHA256` and, for logout, enable *Sign documents*.
Regenerating the SP key pair invalidates the old certificate, so re-import the
new one each time.

User records keep the internal `source` and `auth_sources` values (`local`,
`ldap`, `oidc`, `saml2`, and so on) so management APIs can still delete or check
individual auth sources. The frontend resolves those values against configured
SSO providers and displays them as provider name plus protocol, for example
`Keycloak (OIDC)`, `Corporate LDAP (LDAP)`, or `Local (LOCAL)`.

Administrators can reset passwords for local users with
`POST /v1/users/{user_id}/reset-password`. The endpoint generates a random
password, stores only its bcrypt hash, returns the plaintext password once, and
rejects LDAP users because their password is managed by LDAP.

Online sessions returned by `GET /v1/sessions` include `login_source`. Local
password logins are recorded as `Local (LOCAL)`, while SSO-backed logins use the
configured provider name plus protocol, such as `Keycloak (OIDC)` or
`Corporate LDAP (LDAP)`.

Prometheus metrics can be enabled and exposed through the existing HTTP server:

```yaml
data:
  api:
    metrics: true
    metrics_path: /metrics
```

When enabled, HTTP and gRPC request count and duration metrics are collected
with Kratos' OpenTelemetry metrics middleware and exposed at the configured
HTTP path, for example `http://localhost:8000/metrics`.

Rate limiting can be enabled for both HTTP and gRPC entrypoints:

```yaml
data:
  api:
    ratelimit: true
```

When enabled, the server uses Kratos' default BBR limiter. Requests rejected by
the limiter return `429 RATELIMIT`.

Tracing can be enabled globally for both HTTP and gRPC entrypoints:

```yaml
data:
  api:
    tracing: true
    tracing_endpoint: localhost:4318
```

When enabled, the application sets a global OpenTelemetry tracer provider,
propagates W3C trace context and baggage, and exports spans to the configured
OTLP HTTP collector endpoint.

Service registration is controlled by the top-level `registry` block:

```yaml
registry:
  enabled: false
  driver: etcd
  endpoints:
    - 127.0.0.1:2379
  namespace: /microservices
```

Supported drivers match the Kratos registry implementations: `consul`,
`discovery`, `etcd`, `kubernetes`, `nacos`, `polaris`, and `zookeeper`.
When enabled, the selected registrar is passed to `kratos.New`, so the app
registers and deregisters its HTTP and gRPC endpoints with the application
lifecycle. Common fields are `endpoints`, `namespace`, `username`, `password`,
and `token`; driver-specific fields include `group`, `cluster`,
`service_token`, `protocol`, `ttl_seconds`, `kubeconfig`, `context_path`,
`region`, `zone`, `env`, and `host`.

Etcd:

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

Consul:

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

Nacos:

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

Zookeeper:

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

Kubernetes:

```yaml
registry:
  enabled: true
  driver: kubernetes
  namespace: default
  kubeconfig: ""
```

For in-cluster use, leave `kubeconfig` empty. The Kubernetes registrar patches
the current Pod labels and annotations, so the service account needs permission
to patch pods in the configured namespace.

Polaris:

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

Polaris registry support requires building with `-tags polaris`.

Discovery:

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

If `host` is empty, the discovery driver falls back to the local hostname.

## Session Management

When JWT authentication is enabled, every successful login creates a
`UserSession` record in the database. Each session stores:

- `token_hash` — SHA-256 of the raw JWT string (unique identifier).
- `ip`, `browser`, `os` — parsed from request headers at login time.
- `status` — `active`, `kicked`, or `expired`.
- `login_at`, `last_access_at` — updated on each authenticated request.

The auth middleware verifies the session status on every authenticated request.
A kicked session immediately returns `401 UNAUTHORIZED`. Administrators can
view all sessions at `GET /v1/sessions` and force-logout a session with
`POST /v1/sessions/{id}/kick`.

## Service Accounts

Service accounts allow machines, CI pipelines, and other backend services to
call the API directly using long-lived tokens, without needing an interactive
login flow.

### Token Format

Tokens are generated with the format `svc_<base64url(expiry_8bytes + random_24bytes)>`.
The first eight bytes of the decoded payload encode the Unix expiry timestamp as
a big-endian int64; zero means "never expires". This allows the server to
reject expired tokens before hitting the database.

Tokens are never stored in plain text. The SHA-256 hash is persisted in the
`auth_service_accounts` table.

### Authentication

Service tokens are sent in the same `Authorization: Bearer <token>` header as
JWT user tokens. The auth middleware detects the `svc_` prefix and routes the
request to service account validation instead of JWT validation.

The service account's effective permissions are derived from its assigned roles
using the same role inheritance logic applied to user accounts.

### Management API

| Method | Path | Description |
|--------|------|-------------|
| `POST` | `/v1/service-accounts` | Create a service account and return its token (shown once) |
| `GET` | `/v1/service-accounts` | List service accounts |
| `GET` | `/v1/service-accounts/{id}` | Get a single service account |
| `PATCH` | `/v1/service-accounts/{id}` | Update description, disabled state, or roles |
| `DELETE` | `/v1/service-accounts/{id}` | Delete a service account |
| `POST` | `/v1/service-accounts/{id}/regenerate-token` | Rotate the token |

The full token value is returned **only** in the `CreateServiceAccount` and
`RegenerateServiceAccountToken` responses. Subsequent reads return only the
token prefix for display purposes.

All create, delete, and regenerate operations are recorded in the audit log
under resource type `service_account`.

## Audit Logs

Every mutating operation (create, update, delete, login, logout, kick, 2FA
setup/enable/disable/reset, and token regeneration) is recorded as an
`AuditLog` entry with the acting user's identity, IP address, resource type,
and resource name. Audit logs are append-only; only cleanup jobs remove them
based on the configured retention period.

Audit details use a structured JSON payload for new entries. Field details and
before/after changes are rendered by the frontend audit page in a hover detail
popover. TOTP secrets, QR URLs, and one-time codes are never written to audit
logs.

Query audit logs at `GET /v1/audit-logs`. An optional `action` query parameter
filters by operation type, such as `login`, `create`, `update`, `delete`,
`kick`, `setup_2fa`, `enable_2fa`, `disable_2fa`, or `admin_reset_2fa`.

## System Settings

Runtime-adjustable settings are stored as key-value rows in the
`system_settings` table and managed through the API:

```
GET   /v1/settings          # read current settings
PATCH /v1/settings          # update settings
```

| Key                          | Default | Description                              |
|------------------------------|---------|------------------------------------------|
| `audit_log_retention_days`   | 90      | Days to retain audit log entries         |
| `session_log_retention_days` | 30      | Days to retain session records           |

A cron job runs at midnight each day and deletes records older than the
configured retention periods. Settings take effect at the next midnight run
without a restart.

## Docker

```bash
docker build -t <your-image-name> .
docker run --rm -p 127.0.0.1:8000:8000 \
  -v /path/to/config.yaml:/data/conf/config.yaml:ro \
  <your-image-name>
```
