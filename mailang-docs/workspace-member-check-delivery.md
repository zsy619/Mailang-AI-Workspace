# Workspace 成员归属校验 · 交付说明

- **日期**：2026-12-23
- **对应盘点项**：`feature-inventory-2026-12-23.md` 第六节 P0「workspace 成员归属校验」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

盘点时的实测结论（已复核，仍然成立）：

> 资源级的 workspace 隔离是**存在的**——用空间 2 的 header 读空间 1 的 Bot / 会话，
> 都正确返回 404。真正缺的是**成员关系**这一层：
> `workspace.Resolve(ctx, id)` 直接拿 header 里的 id 去查表，**不检查请求者是否属于该空间**。

在单用户部署下这不可利用（唯一用户是所有空间的 owner）。
一旦有第二个用户，改一个 `X-Workspace-Id` 头就能读写别人的空间。

**本轮实测确认了旧行为确实可利用**（隔离库 + 隔离端口 8902，见第五节）：
用一个不属于该空间的用户 id 构造的空间，改 header 后：

| 攻击 | 旧行为 | 新行为 |
| --- | --- | --- |
| 列出他人空间的 Bot | ✅ 200，返回数据 | ✅ **403** |
| `/session` 读他人空间详情 | ✅ 200，返回空间名 / owner_id / 成员数 | ✅ **403** |
| 在他人空间**创建** Bot | ✅ 200，**真的写进去了** | ✅ **403** |
| 攻击者被自动写入成员表 | ✅ 被加为 `Role: "owner"` | ✅ **不再写入** |

---

## 二、设计

### 2.1 判定依据

请求者对某个空间的访问权，来自两个事实之一：

1. `sys_workspace.owner_id == 当前用户 id` —— 所有权是硬事实，
   **不依赖成员行是否存在**（老库或人工改过的数据可能缺成员行）。
2. `sys_workspace_member` 里存在 `(workspace_id, user_id)` 的成员行。

两者都不满足 → **403 Forbidden**。

> 为什么用 403 而不是 404：404 会暗示「这个资源不存在」，
> 但本平台的空间 id 是 UUID，猜不中；403 更准确地表达「你知道它存在，但你没权限」。

### 2.2 接入点：`workspace.Current()`

`workspace.Current(ctx, c, svc)` 是 **bot / chat / conversation / models / skill
五个模块的共同入口**。在这里卡一次，全平台的越权口子一次堵住。

```
bot/handler.go:50          workspace.Current(...)
chat/handler.go:30         workspace.Current(...)
conversation/handler.go:43 workspace.Current(...)
models/handler.go:39       workspace.Current(...)
skill/skill.go:308         workspace.Current(...)
workspace/handler.go:74    Current(...)          // session
bootstrap/bootstrap.go     workspace.Current(...)
```

### 2.3 依赖注入：接口而非直接依赖 identity 包

`workspace` 模块只依赖一个最小事实——「当前请求者是谁」：

```go
// internal/modules/workspace/service.go
type UserResolver interface {
    CurrentUserID(ctx context.Context) (string, error)
}

func (s *Service) SetUsers(u UserResolver) *Service
```

`identity.Service` 实现了 `CurrentUserID`（内部取 `DefaultUser`）。
装配点在 `internal/router/router.go`：

```go
identitySvc := identity.NewService(deps.DB)
wsSvc := workspace.NewService(deps.DB)
wsSvc.SetUsers(identitySvc)   // 不接这个，校验不会生效
```

**未接入身份模块时跳过校验**（`svc.users == nil`），供既有单元测试与内部调用使用。

### 2.4 修掉 `EnsureOwnerMember` 的自动入组

这是本轮最关键的一处——**旧实现会直接击穿任何成员校验**：

```go
// 旧：只要 workspaceID 和 userID 有值就插入成员行。
// session handler 无条件调用它，于是「改 header 指到别人的空间」
// 会被自动加进那个空间的成员表，校验形同虚设。
func (s *Service) EnsureOwnerMember(ctx, workspaceID, userID) error {
    if n > 0 { return nil }
    return s.db.Create(&Member{..., Role: "owner"}).Error   // ← 无条件
}
```

新实现只在 **userID 确实是该空间 OwnerID** 时才写成员行，
语义从「授权动作」降级为「修复缺失的所有者成员行」。

### 2.5 顺带修掉的两处相关缺口

**（a）skill handler 吞掉错误 → 退化成「不隔离」**

```go
// 旧：取不到空间时返回空串，而空串在 Skill 服务里表示「不过滤空间」，
// 等于给跨空间读取开了后门。
func (h *Handler) workspaceID(ctx, c) string {
    ws, err := workspace.Current(ctx, c, h.ws)
    if err != nil { return "" }        // ← 错误被吞
    return ws.ID
}
```

新实现返回 `(string, error)`，取不到就报错，绝不退化成空串。

**（b）`/bootstrap` 硬编码返回默认空间**

```go
// 旧：无视 header，永远返回最早的空间。切空间后首屏数据是错的。
ws, err := h.deps.Workspaces.Default(ctx)
```

新实现走 `workspace.Current(ctx, c, ...)`，同样过成员校验。
前端 `switchWorkspace` 依赖这个才能真正切到目标空间。

**（c）`GET /bots/:id/skills` 不校验 Bot 归属**

绑定关系此前只要知道 bot id 就能读。新增 `skill.Service.BotWorkspaceID`，
校验 Bot 属于当前空间，否则 404。

---

## 三、代码改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/workspace/service.go` | 新增 `UserResolver` / `SetUsers` / `CurrentUserID` / `ResolveForUser` / `DefaultForUser` / `RequireMember` / `requireMember` / `ListForUser`；重写 `EnsureOwnerMember` |
| `internal/modules/workspace/handler.go` | `Current()` 加成员校验；`list` 只返回可访问空间；`get` / `update` / `delete` 校验成员 |
| `internal/modules/identity/service.go` | 新增 `CurrentUserID(ctx)` |
| `internal/modules/bootstrap/bootstrap.go` | `Default` → `workspace.Current` |
| `internal/modules/skill/skill.go` | `workspaceID` 改为返回 error；`botSkills` 校验 Bot 归属；新增 `BotWorkspaceID` |
| `internal/router/router.go` | `wsSvc.SetUsers(identitySvc)` |
| `mailang-web/src/components/layout/AppSidebar.vue` | 空间列表每次重新拉（修切换器不刷新的旧 bug） |

**无数据库迁移**：`sys_workspace.owner_id` 与 `sys_workspace_member` 都是既有表。

---

## 四、单元测试

新增 `internal/modules/workspace/member_check_test.go`（6 条）：

| 测试 | 覆盖 |
| --- | --- |
| `TestResolveForUserRejectsNonMember` | 跨空间访问被拒（403）；owner 访问自己的空间通过 |
| `TestRequireMemberHonorsMemberRows` | 成员可访问；移除成员行后立即失效 |
| `TestEnsureOwnerMemberDoesNotAddNonOwner` | 非所有者**不**被自动写入成员表；所有者会被补齐 |
| `TestListForUserFiltersInaccessibleSpaces` | 列表只返回可访问空间 |
| `TestResolveForUserWithoutAnyWorkspaceReturns404` | 无可访问空间 → 404（不随便给一个） |
| `TestSingleUserKeepsAccessToOwnWorkspaces` | 单用户对自建空间全部有权；空 id 落到最早空间 |
| `TestResolveWithoutIdentityKeepsOldBehavior` | 未接入身份模块时走旧路径（不回归既有测试） |

### 反向验证（测试确实能捕获缺陷）

逐条把实现退回旧行为，确认测试 **FAIL**：

| 退回的改动 | 失败的测试 |
| --- | --- |
| `requireMember` 永远放行 | `TestResolveForUserRejectsNonMember`、`TestRequireMemberHonorsMemberRows` |
| `EnsureOwnerMember` 恢复无条件插入 | `TestEnsureOwnerMemberDoesNotAddNonOwner` |
| `ListForUser` 退化成返回全部 | `TestListForUserFiltersInaccessibleSpaces`、`TestResolveForUserWithoutAnyWorkspaceReturns404` |

### 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → **14 个包全绿**（含新增的 workspace 包）
- `pnpm typecheck` → 无输出

---

## 五、端到端验证

隔离环境：独立临时库 `test.db` + 独立端口 8901，不碰生产库。

在库里构造了一个**属于另一个用户**的空间 `foreign-ws-0001`，
并在其中放入真实的 Bot、Skill、会话数据。

### 新行为（全部 403）

| 请求 | 结果 |
| --- | --- |
| `GET /session` + 他人空间 header | 403 `无权访问该工作空间` |
| `GET /bootstrap` + 他人空间 header | 403 |
| `GET /bots` + 他人空间 header | 403 |
| `GET /skills` + 他人空间 header | 403 |
| `GET /conversations` + 他人空间 header | 403 |
| `GET /bots/:id`（已知 id）+ 他人空间 header | 403 |
| `POST /bots` + 他人空间 header | 403 |
| `PATCH /spaces/:id`（他人空间） | 403 |
| `DELETE /spaces/:id`（他人空间） | 403 |
| `PUT /bots/:id/skills` + 他人空间 header | 403 |
| `GET /spaces/:id`（他人空间，无 header） | 403 |
| `GET /workspaces`（列空间） | 只返回自己的 2 个空间，**不含他人空间** |

**校验写侧没被改动**：

```
workspace: [('他人空间', 'foreign-user-0001')]
members:   [('foreign-user-0001', 'owner')]     ← 攻击者没被加进来
bots in foreign ws: (0,)                        ← 注入的 Bot 不存在
```

### 旧行为对照（同一套攻击，同一份数据）

用退回旧行为的二进制跑同一组请求：

```
GET  /bots     + 他人空间 header → 200，返回数据
GET  /session  + 他人空间 header → 200，泄露空间名 / owner_id / 成员数
POST /bots     + 他人空间 header → 200，Bot 真的写进了他人空间
成员表 → 攻击者被自动写入，Role = "owner"
```

### 合法路径未受影响

```
GET /bootstrap （自己的空间）   → 200
GET /bots      （自己的空间）   → 200，返回种子 Bot
```

### 生产库冒烟（:8787，真实库）

| 请求 | 结果 |
| --- | --- |
| `GET /session` / `bootstrap` / `bots` / `workspaces` / `skills` / `conversations` | 全部 200 |
| 空间列表 | 只返回「我的空间」（+ 浏览器验证创建的临时空间） |
| SSE 对话链路：`POST /conversations` → `POST /conversations/:id/messages/stream` | 200，`run_started` 事件正常，消息入库 |
| 建空间 → 用它当 header 调 `/bootstrap` → 删空间 → 再用同一 header | 200 → 200 → 404 `workspace not found` |

最后一条值得单说：**空间被删后，客户端 localStorage 里的旧 id 会变成 404**。
这是正确的（不静默回落到别的空间），但前端需要能处理这个 404。
现有前端逻辑是 `session.load()` 失败时清空 `workspaceId` 并重试，
所以能自愈。

### 成员行写入正确性

新建空间后，成员表里**只**多了一条 `(新空间, 当前用户, owner)`，
没有出现「攻击者被写进成员表」的情况。

---

## 六、浏览器可视回归（前端在 :5174）

因为 `/bootstrap` 的行为变了（从「永远返回默认空间」改为「返回请求的空间」），
前端的空间切换必须实际点一次才能确认。已用浏览器子代理跑完 4 个场景，**全部通过**。

| 场景 | 结果 | 观察 |
| --- | --- | --- |
| 1. 创建第二个空间 | ✅ | 跳转 `/spaces/:id`，toast「已创建并进入」，侧栏空间名同步变更，Bot 列表变空 |
| 2. 切回「我的空间」（重点） | ✅ | 侧栏恢复 3 个 Bot（技术分析专家 / 产品策略顾问 / 文案润色师）+ 4 条会话；首页统计 3 Bot / 4 会话 / 4 模型。**无数据串**——新空间内容 0 残留 |
| 3. 切到第二个空间 | ✅ | Bot 列表空、最近分析 0、/bots 页显示「共 0 个智能体」 |
| 4. 刷新页面 | ✅ | 仍停留在第二个空间，没有跳回默认空间 |

全程无 JS 报错、无 console error、无 4xx/5xx。

### 顺带修掉一个前端 bug（浏览器验证发现）

**现象**：新建空间后，不刷新页面的话，切换器下拉里看不到刚建的空间（F5 后才出现）。
**根因**：`AppSidebar.vue` 的 `loadSidebar()` 写的是
`if (!workspaces.value.length) workspaces.value = await listWorkspaces()` ——
只列表为空时拉一次，建完空间后列表还是旧的。
**修复**：改成每次都重新拉。空间列表本来就是低频接口（切空间时才用），
多一次请求换来回列表的正确性。

这个 bug 是**本轮改动之前就存在的**，与成员校验无关；浏览器验证时被顺带发现。
已复验：新建空间后不刷新页面，下拉里能立刻看到新空间（浏览器子代理确认）。

---

## 七、诚实说明与已知边界

### 已验证

- 单元测试 + 端到端（隔离库 + 隔离端口）
- 反向验证：旧行为下测试确实 FAIL、旧二进制下攻击确实成功
- 既有功能未回归（全量测试 + 合法路径 200）

### 未验证 / 已知边界

1. **多用户模式本身仍然不存在**。本轮只补了「**成员归属校验**」这一层，
   身份仍然是单一静态 token（`MAILANG_AUTH_TOKEN`）——
   所有请求都是同一个用户。因此：
   - `UserResolver` 现在总是返回同一个 id；
   - 多用户场景下「每个请求对应哪个用户」仍需按用户签发 token 才能真正落地。
   本轮做的是**把校验逻辑铺好**，让将来的 token 改造只需要换一个 `UserResolver` 实现。

2. **`sys_workspace_member` 的角色语义没有实现**。表里有 `role` 字段，
   但 `Create` / `EnsureOwnerMember` 仍硬编码 `Role: "owner"`，
   没有 RBAC。「成员」与「owner」目前权限相同。

3. **成员邀请 / 增删成员的接口不存在**。`sys_workspace_member` 只能由
   `Create` 写入或手工改库。目前只有一种「加入成员」的途径：
   空间 owner 通过 SQL 插入一行。

4. **生产库未动**。验证全程用隔离库；生产库 `mailang-server/data/mailang.db`
   的 schema 版本不变（无迁移），数据不变。

5. **PostgreSQL 未测**。本轮只用了 SQLite。

6. **前端已做浏览器可视回归**（见第六节），4/4 场景通过，
   并顺带修掉一个切换器列表不刷新的旧 bug。

---

## 八、相关文档

- `feature-inventory-2026-12-23.md` —— 第六节 P0 已标为完成
- `api-contract.md` —— 补充 403 语义与成员校验说明
- `workspace-delete-cleanup-delivery.md` —— 前一轮的删空间清理
- `partial-update-delivery.md` —— 前一轮的 PUT 覆盖语义
