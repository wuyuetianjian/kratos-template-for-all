# 后端问题修复记录 / Backend Fix Log

> 后续所有后端缺陷修复均统一追加记录于此文档。

---

## 2026-11-29

### 1. 修复 `GET /v1/organizations/tree` 偶发丢失下级组织与排序错乱
- **现象**：前端获取组织架构树时偶发显示不全（缺少 2 级或 3 级及以上子部门），刷新后有时恢复正常；同级组织顺序偶尔跳变。
- **根因**：`internal/data/auth.go` 中 `buildOrganizationTree` 直接遍历 Go `map`（`for _, unit := range byID`，每次遍历顺序随机），并按值拷贝（`*unit`）追加至父节点 `Children` 或 `roots`。当某次请求随机先访问父节点后访问子节点时，父节点已作为值副本写入切片，后续对 `byID[parentID].Children` 的追加不会反映到返回结果中，导致下级组织丢失且破坏 SQL 的 `sort_order ASC, id ASC` 排序。
- **修复**：
  - 重写 `buildOrganizationTree`：按 SQL 返回切片顺序构建 `childrenByParent` 与 `rootIDs`，再自底向上递归组装完整子树（带环路保护 `visiting` 集合），确保所有层级 100% 完整且严格保留排序。
  - 新增单元测试 `internal/data/org_tree_test.go`（4 层组织树连续 200 次迭代稳定性测试 + 子节点先于父节点的乱序输入测试）。
- **涉及文件**：`internal/data/auth.go`、`internal/data/org_tree_test.go`
- **验证**：`go test -v -run TestBuildOrganizationTree ./internal/data/...` 全部通过。
