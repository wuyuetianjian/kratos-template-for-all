# 本地认证开关服务端化 / Server-side Local Auth Switch

## 背景 / Background

此前 SSO 管理页的“本地认证”开关只保存在管理员浏览器的 `localStorage` 中，
不会影响其他用户，后端也不会拒绝本地密码登录。

Previously the "Local Authentication" switch on the SSO page was stored only in the
admin's browser `localStorage`; it affected nobody else and the backend never enforced it.

## 需求 / Requirements

1. 新增系统设置 `local_auth_enabled`（存于 `system_settings` 表，默认 `true`）。
2. `GET /v1/settings` 返回该字段；`PATCH /v1/settings` 中该字段为 `optional`，
   未传时保持原值（避免旧客户端/表单把它重置为 `false`）。
3. 公开接口 `GET /v1/sso/providers/public` 返回 `local_auth_enabled`，供登录页使用。
4. `Login` 强制校验：当 `local_auth_enabled=false` 时，**本地账号**（非 LDAP）
   仅允许拥有 `UpdateSystemSettings` 权限的用户（管理员应急入口）登录，
   其他用户返回 `403 LOCAL_AUTH_DISABLED`。LDAP 登录不受影响。
5. 设置变更写入审计日志（沿用 `settingsAuditMap`）。

---

1. New system setting `local_auth_enabled` (in `system_settings`, default `true`).
2. Returned by `GET /v1/settings`; `optional` in `PATCH /v1/settings` — omitted means unchanged.
3. Public `GET /v1/sso/providers/public` returns `local_auth_enabled` for the login page.
4. `Login` enforces it: when disabled, local accounts (not LDAP) may only sign in if they hold
   `UpdateSystemSettings` permission (admin emergency path); others get `403 LOCAL_AUTH_DISABLED`.
5. Changes are audited via `settingsAuditMap`.
