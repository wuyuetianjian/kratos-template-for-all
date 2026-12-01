# P08 外部来源 Connector

对应 P08-01 至 P08-10。保留标准接口与原文支持范围。首个 Wiki 适配器选用 Confluence Cloud。P04 决定用户与来源绑定及源端授权，P05 处理写入、ACL 版本、身份目录、撤权和墓碑，P06 消费已发布正文。

- Connector SDK 分开声明变更拉取、实时授权、委托和原文能力。通用 REST 支持标准增量变更及实时授权回调，使用独立凭据且只连接后台指定的 HTTPS 地址和 CIDR。
- Confluence Cloud 通过配置的令牌代理获取已审核外部主体的短时 OAuth 访问令牌。使用原生当前用户及页面、目录、附件 API 校验真实主体和对象可见性，附件额外校验所属页面和空间。平台不会凭索引账号代替用户核权。
- 从可信变更流按持久化游标获取事件。事件须有源端序号、内容或 ACL 版本及稳定资源 ID。独立服务账号处理原文和 ACL。Webhook 签名及重放校验成功后仅唤醒拉取，周期轮询独立运行。分页失败保留已确认进度，旧事件禁止恢复删除或撤权的资源。
- Confluence 变更流负责空间事件顺序、权限版本、身份目录和删除对账。页面读取原生 ADF 并提取独立文本。目录和附件支持 ACL 同步。可信变更流可提交 UTF-8 文本附件，原生 API 用于核对附件身份、所属页面与版本。仅复制管理员明确允许的数据集。
- 管理后台的 AI 设置负责校验保存 Connector、端点、CIDR、轮询与凭据配置。凭据加密，界面只显示配置状态。同步状态与 Webhook 收据存入主库。提供外部接入契约及实际源权限差分验收步骤，按当前要求延后运行验收。

## 开启与权限

1. 运行 Ent 迁移，新增 `connector_cursors` 与 `connector_webhook_receipts`。开启 AI、权限中心和知识入库。开启检索时另行配置 P06。后端须能访问选定的 HTTPS 端点，公网入口只开放所需的 Webhook 路径。
2. 在「管理后台 → AI 设置 → 外部来源」添加实例。每个 Connector 配置一个来源和数据集，ID 与 P04 的 `provider_id` 一致。Connector ID 与 P04 的独立回调 Provider ID 共用命名空间。配置 `feed_url`、CIDR、轮询时长、请求时长和租约，租约须大于请求时长。填写凭据并测试连接，通过后保存，即时应用。
3. 在「来源策略」注册 `mode: live`，使用相同 `identity_domain`、`policy_version`、`provider_id`，启用目标数据集。需要复制 ACL 快照时配置 `ingestion.permission_mode: source_authoritative`。只保留版本并依赖源端实时决策时使用 `live_authorization` 和 `inheritance: provider`。源端分类可高于 Connector 配置下限。配置 `identity_dataset_id` 后，目录快照参与对已审核绑定的复核。
4. 分配两个平台 Service Account。内容账号需要 `Ingest` RPC、`ai.knowledge.ingest` 和数据集的 `ingest` 规则及账号作用域。ACL 账号按使用的事件分配 `ReplaceACL`、`Move`、`DeleteResource`、`Revoke`、`SyncIdentities`、`SyncGroups` 权限以及 P05 对应的 `publish_acl`、`move`、`delete`、`revoke`、`identity_sync`、`group_sync` 数据集动作。
5. 在「外部身份绑定」按来源与平台用户提交证据。由另一名审批人确认，Confluence 的主体填真实且不可变的 Atlassian `accountId`。同步外部用户和组只更新目录，核验仍需管理员完成。撤销或停用后，后续实时核权返回拒绝。
6. 同步运维使用 `ai.connectors.manage` 和对应的 Connector RPC 权限。在同步面板刷新进度或立即拉取。若更换变更流地址，新地址须继续使用现有序号和游标。复用相同 Connector ID 时，来源、数据集、身份域、适配器类型和原生空间绑定必须保持一致。

`GET /v1/ai/connectors` 查询活跃配置和最近同步进度。 `POST /v1/ai/connectors/{id}/sync` 只要求 Worker 尽快拉取。Webhook 与手动请求同时到达时，Worker 以数据库租约串行推进该实例。

## 通用 REST 变更流和回调

变更流接收 HTTPS POST 与专用 Bearer 凭据。请求包含 `request_id`、`system_id`、`dataset_id`、上次确认的 `cursor`、`after_sequence` 和 `limit`。初始游标为空、序号为 0。响应回显请求标识、来源、数据集与输入游标，并返回 `changes` 和 `more`。每个事件必须有稳定 ID、恰好递增 1 的 `sequence` 和对应位置的非空游标。已发出的事件和游标应保持不可变，历史断档应由源端补齐。删除、撤权和移动必须发显式事件。

以下是开始同步前先登记页面 ACL 的最小示例。正文随后以 `ingest` 推送，内容账号用 `reuse_existing: true` 引用同一 ACL 版本。ACL 条目使用每条规则一个 `action` 的 JSON 形状。

```json
{
  "request_id": "request-id-from-platform",
  "system_id": "wiki-prod",
  "dataset_id": "kb",
  "cursor": "",
  "changes": [{
    "id": "evt-1",
    "sequence": 1,
    "cursor": "position-1",
    "kind": "replace_acl",
    "native_version": 3,
    "mutation": {
      "source": { "system_id": "wiki-prod", "dataset_id": "kb", "resource_id": "page:42", "resource_type": "page" },
      "permission": {
        "mode": "source_authoritative",
        "acl_version": 1,
        "entries": [{ "subject_type": "external_group", "subject_id": "kb-readers", "action": "retrieve", "effect": "allow" }]
      }
    }
  }],
  "more": false
}
```

`ingest` 事件提供 `document.content_version`、MIME、正文和 SHA-256 摘要。Confluence 页面事件提供原生版本即可，由 Connector 从 ADF 提取正文与摘要。支持的事件还有 `move`、`revoke`、`delete`、`identities` 与 `groups`。目录事件在 `directory` 字段携带同一来源和数据集、`snapshot_version` 以及对应的 `identities` 或 `groups` 完整快照。ACL、移动和删除等字段沿用 P05 状态机和版本规则。源端使用持久化的增量流和周期性全量对账产生删除事件。平台删除依据为显式墓碑事件。

实时授权回调按 P04 的标准 JSON 批次协议接收已验证的外部主体与资源目标。响应必须回显 `request_id` 和 `system_id`，提供相同 `policy_version`、将来的 `expires_at` 以及每项明确的布尔 `allowed`。授权项要精确匹配数据集、资源、动作、内容版本和 ACL 版本。遗漏、结构不符、失效、超时和熔断都拒绝。授权回调凭据只发给注册的回调地址。[P04 授权回调示例](temperate-agent-p04.md#实时回调协议)

## 签名 Webhook

向 `POST /v1/ai/connectors/{id}/webhook` 发送 JSON，例如 `{"event_id":"notification-42"}`。头 `X-Temperate-Timestamp` 为十进制 Unix 秒。头 `X-Temperate-Signature` 形如 `sha256=<hex>`，使用 Webhook 密钥对以下字节计算 HMAC-SHA256。

```text
tpc-v1\n + connector_id + \n + timestamp + \n + 原始 HTTP 正文字节
```

`\n` 表示换行字节。不要在签名后重新序列化 JSON。验签及时钟检查成功后返回 HTTP 202。同一个通知 ID 在受理窗口内只安排一次拉取。通知只唤醒拉取，身份、ACL 和正文由变更流写入，丢失通知由周期轮询补齐。

## Confluence Cloud

原生地址填写 `https://api.atlassian.com/ex/confluence/<cloudId>/wiki`，配置该地址的出站 CIDR 和唯一允许的 `space_id`。同步凭据是独立的受限 OAuth 账号令牌。已审核终端用户的 OAuth 令牌由部署方的令牌代理交换，需要按 Atlassian API 文档授予当前用户、页面、目录和附件读取范围。代理端使用 RFC 8693 表单参数，验证请求的专用 Bearer 客户端凭据及短时 HS256 `subject_token`，校验发行者 `temperate`、请求受众、`jti`、身份域、系统、数据集和原生 API audience。代理只为已存在的源端用户委托授予 OAuth 令牌。返回签发令牌类型、Bearer 类型和过期时长，Temperate 的使用期限另受当前请求截止时间约束。[Atlassian Confluence OAuth 2.0](https://developer.atlassian.com/cloud/confluence/oauth-2-3lo-apps/) [RFC 8693](https://www.rfc-editor.org/rfc/rfc8693)

原生资源用 `page:<id>`、`directory:<id>` 或 `attachment:<id>` 区分。附件适配器支持页面直属附件，核对附件本身和所属页面的访问权限与空间。变更流维护事件顺序、ACL 版本和可见性变更。目录事件只登记 ACL 和继承节点。文本附件由可信变更流提供同版本内联文本，适配器复核原生标识、版本、类型、字节数及父页面。二进制附件仅同步 ACL 和版本字段。页面从原生 API 读取指定版本的当前 ADF，解析允许的文本节点，避免宏、引用嵌入和远程下载。原生页面已更新时，适配器允许丢弃过期且不写 ACL 的正文事件，由最新事件补齐。[页面 API](https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-page/) [目录 API](https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-folder/) [附件 API](https://developer.atlassian.com/cloud/confluence/rest/v2/api-group-attachment/)

## 差分验收

在隔离的真实空间准备两个用户、上下级页面、目录和附件。逐项对照源端登录后的可见性与平台运行时授权，覆盖继承、附件跨空间、组成员变化、撤权、移动、删除、旧内容版本、令牌代办对象错误、过期和回调超时。模拟漏发通知、重复通知、拉取半页中断与多副本同抢租约，确认游标可恢复且权限不会回退。生产私有数据启用前遵循后续阶段的安全门禁。

本阶段完成构建、代码生成和静态检查。实际 Confluence、令牌代理、变更流部署与差分验收尚待联调。
