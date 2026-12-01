# P04 权限中心

对应路线图 P04-01 至 P04-13。交付权限基础能力与标准接口。沿用此前要求，本轮完成构建校验，差分测试和真实源联调延后。

## 范围与实施顺序

1. 持久化带版本的来源策略和外部身份。每个来源事务包含数据集、资源树、ACL、来源账号范围、Agent 绑定及撤权 epoch。保留资源墓碑及版本栅栏。
2. 使用平台认证后的身份、主库权限和来源策略执行单条、批量和数据集范围查询。外部资源逐项验证实时回调的身份、版本、结果和有效期。默认拒绝，审计仅保存决策元数据。
3. 从可信运行记录绑定工具上下文。工具注册方解析实际动作和参数，网关消费一次性许可前复核目标、参数摘要、身份、版本与期限。

策略管理与身份审核分别授权。外部身份绑定需要提交不可变身份和证据引用，由另一位有审核权的用户核验后生效。退出或撤销使相关版本失效。

策略快照适用于 P04 的有界授权控制面。P05 的入库和 P06 的检索通过此中心读取权威 epoch 并复核资源版本。P08 将接入真实 Wiki 权限语义。

## 接口

- `POST /v1/ai/authorization/check` 与 `batch-check` 检查当前调用主体。资源校验需要来源、数据集、资源、动作、内容版本、ACL 版本和 epoch。批量结果与请求顺序一致。允许项包含当前 epoch 和资源权限集摘要，拒绝项不返回资源元数据。
- `POST /v1/ai/authorization/dataset-scope` 计算来源下当前用户的检索候选数据集。可传入数据集白名单以缩小范围。读取具体资源仍需带版本检查。
- `GET|PUT /v1/ai/authorization/sources/{source_id}` 读取或替换完整策略。首次注册使用 `epoch: 0`，更新使用当前返回值并提交完整快照。移除资源保留停用墓碑。恢复被撤资源需要推进内容和 ACL 版本。
- `PUT /v1/ai/authorization/sources/{source_id}/identities/{user_id}` 提交身份与证据引用。初始版本为 0。审核人员通过同一路径的 GET 读取待审核信息，并 POST `/review` 提交 `verified` 或 `revoked`。核验人与提交人需不同。验证有效期由 `identity_ttl` 控制。

## 判定规则

- 用户凭已验证的 JWT、会话和主库角色授权，服务账号还需命中指定来源与数据集的写入或发布 ACL 范围。入库方在发布 ACL 时需要分别取得写入与 ACL 发布两项许可。组织继承须在对应规则显式开启。
- 数据集 ACL 采用拒绝优先。资源 ACL 支持目录、页面、文件与附件，以及 `deny_overrides`、`nearest` 和外部来源的 `provider` 模式。`nearest` 采用距离资源最近的匹配层，同层拒绝优先。`stop_inheritance` 可切断更上层 ACL。每一级祖先都须有效。
- `live` 来源需通过注册 HTTPS Provider 的实时授权。仅接受关联 ID、系统 ID、策略版本、资源、动作、内容版本、ACL 版本均匹配且未过期的明确允许；回调超时、遗漏、重复或版本差异导致对应授权拒绝。`simulated` 来源使用策略中的合成授权规则，并由单独的 `enable_simulated` 控制。
- 主库存放 `external_systems`、`external_identities` 与授权审计。策略和身份变动推进同一来源 epoch。缓存仅保留不可变的编译策略，读取和放行前复核主库。资源 ACL 继承路径拆成可复用权限集，以 SHA-256 规范摘要标识。
- Tool Gateway 从本人有效运行绑定 Agent、运行、模型和会话。注册适配器负责规范目标和参数，一次性许可绑定摘要、epoch 和有效期。执行前后复核授权。P04 提供网关基础层，P07 注册实际业务工具。模型外发仍经 P02 模型网关复核。

## 服务配置

先通过项目现有 Ent 迁移流程应用 `external_systems`、`external_identities`、`ai_runtime_settings`，并将 `audit_logs.detail` 扩展为文本列。授权中心、模拟来源均默认关闭。在后台 [AI 设置](temperate-agent-p05.md#数据库配置) 的「授权中心」页配置开关、限额与 Provider，保存后即时生效。来源策略和身份审核提交后按新 epoch 判定。

下列 YAML 展示首次保存前可加载的旧配置结构。数据库存在设置时，运行时读取数据库。入站请求超时和 JWT 鉴权继续使用部署配置。
```yaml
data:
  api:
    auth: true
server:
  http:
    timeout: 5s
  grpc:
    timeout: 5s
ai:
  enabled: true
  authorization:
    enabled: true
    enable_simulated: false
    max_batch: 50
    max_policy_bytes: 1048576
    max_provider_response_bytes: 262144
    provider_timeout: 2s
    permit_ttl: 10s
    identity_ttl: 86400s
    providers: []
```

- `ai.enabled` 是 AI 总开关。`ai.authorization.enabled` 控制权限中心。P04 自身无需开启 `ai.chat.enabled`，Tool Gateway 绑定现有对话运行时需要相应运行处于活动状态。
- `max_batch` 是单次批量检查的目标数上限，支持 1 至 500，也限制显式数据集过滤列表和身份绑定组列表。示例为 50。
- `max_policy_bytes` 限制单个来源序列化策略的字节数，包含保留的资源墓碑。示例为 1 MiB。`max_provider_response_bytes` 限制单次实时回调响应正文，示例为 256 KiB。应按来源规模和网关请求限制一起配置。
- `provider_timeout` 是单次来源批量回调预算。`server.http.timeout` 和 `server.grpc.timeout` 是整个入站请求预算，还需覆盖主库查询与审计。示例的 5 秒会影响使用该服务端配置的其他接口，部署时结合现有超时设置调整。
- `permit_ttl` 是工具许可的最长寿命，实际寿命还受运行、JWT 和源端判定有效期约束。`identity_ttl` 从审核通过时起算，示例为 24 小时。续期需要重新提交并由另一位审核人核验。
- `enable_simulated` 只用于隔离环境的合成来源。`providers: []` 可用于平台本地来源，或在显式开启模拟开关后使用模拟来源。

### 注册实时 Provider

在「授权中心」添加提供方，并填写 ID、HTTPS 回调地址及允许的 CIDR。再填写同一提供方的访问令牌。令牌以加密形式保存在数据库。将 ID 写到来源策略的 `provider_id`。服务校验 TLS 证书，按配置的 CIDR 拨号，并拒绝重定向。

提供方 ID 必须唯一，可含小写字母、数字、连字符和下划线。启用授权中心时，保存前校验回调地址、CIDR 和令牌是否齐全。变更地址或 CIDR 时重新输入令牌。旧部署中同一地址和 CIDR 的 `token_env` 值随首次保存迁入数据库。

### 配置来源与权限

1. 在平台角色中分配 `ai_authorization` 模块的动作。策略管理员需 `read_policy`、`write_policy`。身份提交人需 `submit_identity`，独立审核人需 `read_identity`、`review_identity`。用户按需取得 `check`、`batch`、`scope`，并取得 `knowledge_read`。使用已注册工具的用户还需 `run_agent` 和 `execute_tool`，策略的 `agents` 列表须包含对应 Agent、工具、数据集和动作。服务账号按需取得检查入口权限及 `knowledge_ingest`、`acl_publish`，同时在来源策略的 `accounts` 中绑定该账号的准确 ID、数据集和动作。
2. 通过 `PUT /v1/ai/authorization/sources/{source_id}` 提交完整来源策略。请求顶层 `epoch` 首次为 0，后续使用 GET 返回的当前值。设置 `policy.enabled: true` 及所需数据集的 `enabled: true`。本地来源使用 `mode: local`，身份域、Provider ID 和源端策略版本留空。真实来源使用 `mode: live`，填入稳定的 `identity_domain`、已注册的 `provider_id` 和源端实际返回的 `policy_version`。模拟来源用 `mode: simulated`，填入身份域和策略版本，Provider ID 留空。
3. 给数据集和资源分别配置 ACL。规则字段为 `subject_type`、`subject_id`、`action`、`effect` 与可选的 `inherit`。例如，`subject_type: user`、`subject_id: "42"`、`action: read`、`effect: allow` 表示平台用户 42 的读取允许。平台用户、角色、组织和服务账号的主体 ID 用十进制字符串。会话身份和角色取自已验证的登录或服务账号凭据。批量校验与范围查询同样受 RBAC 约束。
4. 对真实或模拟来源，提交目标用户的不可变外部主体 `subject`、证据引用 `evidence_ref` 与可选的 `groups`，将首次身份版本设为 0。另一名审核员读取待审核记录，传当前版本和 `decision: verified`。用 `decision: revoked` 撤销。身份操作会递增来源 epoch，资源校验需使用更新后的 epoch。

例如，将以下 JSON 作为首次 `PUT /v1/ai/authorization/sources/local-handbook` 的请求体，替换 `"42"` 为实际平台用户 ID。资源读取需同时满足数据集和资源两层规则。

```json
{
  "epoch": 0,
  "policy": {
    "mode": "local",
    "inheritance": "deny_overrides",
    "enabled": true,
    "datasets": [
      {
        "id": "handbook",
        "enabled": true,
        "rules": [
          {"subject_type": "user", "subject_id": "42", "action": "read", "effect": "allow"}
        ]
      }
    ],
    "resources": [
      {
        "dataset_id": "handbook",
        "id": "page-10",
        "kind": "page",
        "active": true,
        "content_version": 1,
        "acl_version": 1,
        "rules": [
          {"subject_type": "user", "subject_id": "42", "action": "read", "effect": "allow"}
        ]
      }
    ]
  }
}
```

使用该用户的登录会话调用 `POST /v1/ai/authorization/check`。在 `target` 中填入 `source_id: local-handbook`、`dataset_id: handbook`、`resource_id: page-10`、`action: read`、两个版本及 PUT 响应的 `epoch`（请求字段名为 `security_epoch`）。这个示例仅授予 `read`，检索候选数据集需要另外配置 `retrieve`。

### 实时回调协议

权限中心以 JSON POST 调用配置的 URL，并使用服务端 Bearer 密钥。示例请求如下。

```json
{
  "request_id": "req-example",
  "system_id": "wiki-prod",
  "principal": {
    "external_user_id": "external-subject-42",
    "identity_domain": "wiki-directory"
  },
  "resources": [
    {
      "source_id": "wiki-prod",
      "dataset_id": "handbook",
      "resource_id": "page-10",
      "action": "read",
      "content_version": 3,
      "acl_version": 2,
      "security_epoch": 4
    }
  ]
}
```

Provider 应返回 HTTP 200 和以下结构。实际 `expires_at` 应由 Provider 生成一个尚未过去的短期 RFC 3339 时间。客户端超时、主体或版本无法核验时，对应资源保持拒绝。

```json
{
  "request_id": "req-example",
  "system_id": "wiki-prod",
  "policy_version": "policy-7",
  "expires_at": "2026-11-30T08:00:05Z",
  "decisions": [
    {
      "dataset_id": "handbook",
      "resource_id": "page-10",
      "action": "read",
      "content_version": 3,
      "acl_version": 2,
      "allowed": true
    }
  ]
}
```

返回的请求 ID、系统 ID 和策略版本必须匹配，逐项判定需匹配数据集、资源、动作和两个版本。每个判定应明确给出布尔值 `allowed`。修改端点证书、DNS 或连接地址时，确认实际连接地址仍命中服务配置。回退时保存关闭 `ai.authorization.enabled` 的设置，数据库保留审计和策略。

## 验收状态

真实 Wiki 仍缺少可验证的 API 与权限资料，生产私有数据接入待联调验收。差分验收覆盖来源拒绝优先与最近层覆盖、独立附件拒绝、跨来源同名主体、失效身份、回调部分失败和并发撤权。

Ent、Protobuf、OpenAPI 和 Wire 已生成，Go 1.26.4 后端构建通过。P04-13 的审计接口已实现，差分测试按当前交付范围延后。目标环境迁移及联调待执行。
