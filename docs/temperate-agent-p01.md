# Temperate AI Agent P01 基础工程

对应工作区开发路线图 P01 和 V4 第 12、30、31、40 章。本次范围为标准接口与基础功能。测试、兼容性验证、外部存储探测和 Wiki 联调延后。

## 范围

- 在现有 Kratos 进程内通过 Wire 初始化 Agent、Model、Knowledge、Authorization 四个中心。以 Protobuf 定义服务配置和统一错误码。
- `ai.enabled` 在后台「AI 设置」维护，默认为 `false`。
- 复用现有认证上下文与 RBAC 边界。租户、来源、外部身份和委托由后续权威绑定解析。

## P01 契约

- `api/agent/v1/error_reason.proto` 定义统一失败码，保留 V4 第 27 章的 HTTP 状态。入库成功状态 `INGESTION_ACCEPTED` 随 P05 的 202 响应契约引入。资源不存在与不可见统一对外返回 `RESOURCE_NOT_FOUND`。
- `ai.<module>.<action>` 为 AI 授权动作标识。例如 `ai.agent.run`、`ai.model.use`、`ai.knowledge.read`、`ai.knowledge.ingest`、`ai.knowledge.acl.publish`。P02/P04 将实际 RPC operation 映射到现有平台 RBAC，再叠加 AI 资源级授权。任何必要条件未知、过期或出错均拒绝。
- `Principal` 仅从本地已验证 auth context 构造，身份键为 `(kind, id)`。同 ID 的用户与服务账号仍是不同主体。租户、来源、用户委托和外部身份由后续权威绑定产生，查询入参不能授权。
- 审计事件记录 actor、有效 subject、scope、资源 ID、动作、判定原因、ACL 版本、security epoch、run/trace、时间。事件持久化在后续授权阶段接入。正文、凭证、原始 ACL、完整工具参数和模型输入输出均不进入此契约。
- 主程序持有四个经 Wire 初始化的中心。开关关闭时返回 `AI_DISABLED`。启用后，缺少认证返回 `UNAUTHENTICATED`，尚未接入授权实现时返回 `AUTHORIZATION_UNAVAILABLE`。

## 配置与生成

从后台保存至主库后，即时应用 `ai.enabled`。首次保存前从现有挂载配置加载初值。详见 [AI 设置部署](temperate-agent-p05.md#数据库配置)。使用 `make api config` 生成 Protobuf，使用 `go generate ./cmd/temperate` 生成 Wire 装配。

模型、Wiki 与存储接入随对应功能引入运行时依赖。P01 技术验证与 G1 验收待后续执行。
