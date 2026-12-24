# Skill 保留期清理 · 全量局部更新 · 孤儿清理接口 · 交付说明

- **日期**：2026-12-23
- **对应待办**：上一轮交付文档里列的三条已知边界
- **状态**：✅ 三项全部交付并验证

---

## 零、这一轮的三条边界从哪来

上一轮（`skill-trash-and-orphans-delivery.md`）在「诚实说明」里留了三条：

| 边界 | 本轮 |
| --- | --- |
| Skill 回收站没有保留期清理，已删的行会一直留着 | ✅ 已修 |
| 仓库里还有 8 处 `Save()` 没改，只有 conversation 有明确并发写者 | ✅ 全部改掉 |
| 巡检能**发现** `ai_bot_revision` 孤儿，但没有接口能清理 | ✅ 加了清理接口 |

---

## 一、Skill 回收站保留期清理

### 1.1 复用同一个保留期

会话回收站本来就有 janitor 按 `MAILANG_TRASH_RETENTION_DAYS`（默认 30 天）清理。
Skill 回收站**共用同一个保留期**——两者都是「误删可恢复」的用户数据，
保留多久应该一致，用户不该记两个数字。

### 1.2 清理时必须连绑定一起清

```go
// ai_bot_skill 是可选表（早期部署没有）
if tx.Migrator().HasTable("ai_bot_skill") {
    tx.Exec(`DELETE FROM ai_bot_skill WHERE skill_id IN ?`, ids)
}
tx.Exec(`DELETE FROM ai_skill WHERE id IN ?`, ids)
```

留着绑定行的话，它会指向一个不存在的 Skill——
绑定查询会静默少一条，用户看不出「为什么刚绑的 Skill 不见了」。

### 1.3 改动

| 文件 | 改动 |
| --- | --- |
| `internal/platform/maintenance/janitor.go` | `Stats` 加 `ExpiredSkillTrash` / `PurgedSkills`；`Run` 加第 4 步；`collect`（Preview）同步统计；新增 `purgeExpiredSkills` |

`Stats.Empty()` 与 `String()` 也同步更新了——不然后台日志会漏报这一项。

### 1.4 测试（4 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestJanitorPurgesOnlyExpiredSkillTrash` | 过期销毁 + 绑定一起清 + 在用与近期保留 |
| `TestJanitorPreviewCountsSkillTrashWithoutDeleting` | dry-run 不删 |
| `TestJanitorRetentionZeroKeepsSkillTrash` | 保留期为 0 时不清 |
| `TestJanitorToleratesMissingSkillTable` | 老部署没有 `ai_skill` 表时不失败 |

**反向验证**：退回「不清理 Skill 回收站」→
`TestJanitorPurgesOnlyExpiredSkillTrash` FAIL（`expired skill trash = 0, want 1`）。

---

## 二、全量局部更新：8 处 `Save()` 全部改掉

### 2.1 为什么要做

上一轮只在 conversation 上改了 `Save(整行)`，理由是「只有它有明确的并发写者」。
这一轮把其余 7 处也改了，理由是**同一个模式会一直制造新的坑**：

- 每加一个字段到某张表，就多一个「整行写回会盖掉别人改动」的地方；
- `Save` 还会把 `updated_at` 按旧值写回，`autoUpdateTime` 形同失效。

### 2.2 共享工具：`dbhelper.ChangedColumns`

问题在于「哪些列真的变了」不好算，尤其列名：
`APIKeyCiphertext` → `api_key_ciphertext`、`ModelID` → `model_id`、`IsDefault` → `is_default`。

**自己实现命名规则是最容易出错的地方**，所以直接用 Gorm 的 `NamingStrategy`：

```go
// internal/platform/dbhelper/changed.go
func ChangedColumns(db *gorm.DB, model any, original, updated any) (map[string]any, error)
```

- 用 `DryRun` + `Statement.Parse` 拿到真实列名
- 永远跳过 `id` / `created_at` / `deleted_at` / 主键
- 指针字段按「指向的值」比较（nil vs nil 相同）
- 接受指针与值两种传法（`before := *cfg` 与 `before, after := &a, &b` 都行）

### 2.3 改动的 7 处

| 位置 | 改法 | 理由 |
| --- | --- | --- |
| `identity/service.go` | `Updates(changed)` | 单用户模型下并发风险低，但整行写回会把 `username` / `email` 的陈旧值也写一遍——将来接多用户时这就是坑 |
| `workspace/service.go` | `Updates(changed)` | `owner_id` 是「谁是所有者」的硬事实，整行写回会把陈旧的也写一遍 |
| `skill/crud.go` | `Updates(changed)` | `ai_skill` 有第二个写者 `EnsureSeedInstructions`（补 instruction）——改个名称就会把刚补的指令盖回空 |
| `models/service.go`（配置） | `Updates(changed)` | `clearDefault` 把同空间其它配置的 `is_default` 置成了 false，整行写回会盖掉别人的改动 |
| `models/service.go`（供应商） | `Updates(changed)` | `builtin` 决定「能不能改协议」，不该被普通更新碰 |
| `models/service.go`（模型分类） | `Update("category", …)` | 模型行还有价格更新的写者 |
| `bot/service.go` | `Updates(changed)` | `workspace_id` 是数据隔离的依据，绝不能被意外覆盖 |
| `bot/revision.go`（回滚） | 显式列出全部可配置列 | 回滚是「把整个配置换回快照」，**故意**写全部列；但仍不写 `id` / `workspace_id` / `created_at` |

改完后：

```
grep -rn "\.Save(" internal/ | grep -v _test
→ ✅ 没有剩余的 Save() 调用
```

### 2.4 回滚路径为什么不也用 `ChangedColumns`

回滚的语义是「把整个配置换回快照」——快照里没提到的字段也要退回去。
所以那里用的是**显式列出全部可配置列**，而不是「只写变化的列」。

但仍然不写 `id` / `workspace_id` / `created_at`：
它们不是配置的一部分，回滚不该动它们。

### 2.5 测试（`dbhelper` 包 8 条 + 各模块既有测试）

`dbhelper` 包的测试分两类：

**（a）工具本身的正确性**（5 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestChangedColumnsOnlyReturnsModified` | 只返回真正变化的列 |
| `TestChangedColumnsUsesGormNamingStrategy` | 列名用 Gorm 的规则（`api_key_cipher`） |
| `TestChangedColumnsSkipsPrimaryKeyAndTimestamps` | 主键与创建时间不算变化列 |
| `TestChangedColumnsHandlesPointerFields` | nil vs nil、nil vs 值 |
| `TestChangedColumnsRejectsTypeMismatch` | 类型不一致报错而不是静默返回空 |

**（b）它要解决的问题本身**（3 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestPartialUpdateDoesNotOverwriteOtherWriters` | 局部更新不会盖掉另一个写者的改动 |
| `TestFullRowSaveLosesOtherWritersChanges` | **对照**：整行 Save 确实会盖掉（记录旧行为的危害） |
| `TestPartialUpdateSQLOnlyTouchesChangedColumns` | 抓 SQL，断言 SET 子句里只有变化的列 |

第（b）组里 `TestFullRowSaveLosesOtherWritersChanges` 是**故意演示旧行为有问题**的——
它不是测试我们的实现，而是把危害记录下来。

### 2.6 端到端

Bot 的部分更新与版本回滚：

```
PUT {"description":"新描述"}  → desc=新描述，prompt=原提示词（未被动）✅
版本列表                       → v2「修改了 简介」、v3「回滚到 v1」✅
回滚到 v1                      → desc=原描述，prompt=原提示词 ✅
删除 Bot                       → 版本快照一并清掉，孤儿数 0 ✅
```

---

## 三、孤儿行清理接口

### 3.1 接口

```
GET  /api/v1/maintenance/orphans              巡检（只读）
POST /api/v1/maintenance/orphans/cleanup      清理（默认试运行）
```

`cleanup` 与 `maintenance/cleanup`（janitor）一样：**不加 `confirm=1` 就是 dry-run**。
清理是不可逆的，必须显式确认。

### 3.2 关键设计：传递闭包

这是本轮最容易漏的一处，**测试直接把它逼出来了**。

场景：有个 Bot 指向一个已删除的空间（它是孤儿），
而有条绑定指向这个 Bot。

- **只按顺序删**（先子后父）：
  1. 删绑定 —— 此时 Bot **还在** → 绑定不算孤儿 → **没删**
  2. 删 Bot —— 绑定行瞬间变成新孤儿

  清理完还是脏的。

- **传递闭包**（正确做法）：
  判定绑定为孤儿时，看它的 Bot **是否会被删**（即 Bot 的空间是否也不存在）。
  父行会被删 → 指向它的子行也是孤儿。

所以判定条件是：

```sql
-- 绑定是孤儿：Bot 不存在，或 Bot 会被删；Skill 不存在，或 Skill 会被删
(NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = ai_bot_skill.bot_id)
 OR EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = ai_bot_skill.bot_id
      AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = b.workspace_id)))
OR (NOT EXISTS (SELECT 1 FROM ai_skill s WHERE s.id = ai_bot_skill.skill_id)
 OR EXISTS (SELECT 1 FROM ai_skill s WHERE s.id = ai_bot_skill.skill_id
      AND NOT EXISTS (SELECT 1 FROM sys_workspace w WHERE w.id = s.workspace_id)))
```

### 3.3 踩到的两个 SQL 坑

**（a）`DELETE` 语句里不能用 `SELECT` 的别名**

```sql
-- ❌ SQL logic error: no such column: bs.bot_id
DELETE FROM ai_bot_skill WHERE NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = bs.bot_id)

-- ✅ 用表名限定
DELETE FROM ai_bot_skill WHERE NOT EXISTS (SELECT 1 FROM ai_bot b WHERE b.id = ai_bot_skill.bot_id)
```

**（b）不能靠「哪些表一定存在」的清单**

巡检的规则覆盖所有业务表，但每张表在老部署里都可能是后来才加的。
直接问数据库（`Migrator().HasTable`）比维护清单可靠。

### 3.4 测试（5 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestCleanupRemovesOrphansOnly` | 只删孤儿，在用的 Bot / Skill / 绑定都保留 |
| `TestCleanupDryRunChangesNothing` | 试运行不删 |
| `TestCleanupLeavesNoOrphans` | **清理完再巡检必须干净** |
| `TestCleanupRemovesChildrenOfDoomedParents` | **传递闭包**：指向「即将被删的 Bot」的绑定也要清 |
| `TestCleanupDeletesChildrenBeforeParents` | 子表先删，清理后不产生新孤儿 |
| `TestCleanupToleratesMissingOptionalTables` | 缺表时不失败 |

**反向验证**：退回「只看父行不存在」→ 两条测试 FAIL：

```
--- FAIL: TestCleanupRemovesChildrenOfDoomedParents
    bindings to doomed bot survived: 2
--- FAIL: TestCleanupDeletesChildrenBeforeParents
    binding to deleted bot survived: 1
```

### 3.5 端到端（隔离库 :8904）

```
造孤儿：孤儿 Bot + 2 条绑定 + 1 条版本快照 + 孤儿 Skill

巡检       → total: 4（ai_bot / ai_skill / ai_bot_skill / ai_bot_revision）
试运行清理 → dry_run: true, total: 4；数据一行没少 ✅
确认清理   → dry_run: false, total: 4
再巡检     → clean: true ✅
数据核对   → bots 3（种子）、revs 3（种子）、skills 6（种子）、binds 0 ✅
```

---

## 四、回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → **15 个包全绿**（新增 `dbhelper` 包）
- `pnpm typecheck` / `pnpm build` → 无改动，未受影响
- 生产库：1 空间 / 3 Bot / 3 会话 / 6 Skill / 3 版本 / 孤儿 0（测试数据已清理）

---

## 五、诚实说明与已知边界

### 已验证

- 单元测试 + 4 组反向验证
- 端到端（隔离库 + 生产库冒烟）
- Bot 部分更新与版本回滚的端到端
- 生产库已恢复到原状

### 未验证 / 已知边界

1. **孤儿清理没有 UI 入口**。只能调 API。
   盘点里「备份/清理无 UI 入口」那条技术债**依然存在**，
   本轮只是给清理多了一个 API，UI 还是没有。

2. **孤儿清理只处理「指向已不存在对象」的行，不处理「指向已删除空间」的行**——
   等等，实际上后者也处理（`workspaceGone` 条件就是它）。
   但**软删除**的空间不算：空间是硬删除的，所以不存在这个问题。

3. **并发清理没有加锁**。多副本部署时两个实例同时清理同一批行，
   第二个实例的 `DELETE` 会影响 0 行（幂等），不会出错，但日志会重复。
   这与 janitor 是同一个已知问题（盘点里的「多副本无分布式锁」）。

4. **`dbhelper.ChangedColumns` 只处理了标量与指针字段**。
   结构体字段（除 `time.Time` 外）按 `DeepEqual` 比较——
   嵌套结构体如果有 slice 字段，语义上可能不准。
   当前用到的模型里没有这种字段。

5. **`models.UpdateConfig` 的 `before` 快照是值拷贝**，
   而 `cfg` 是指针——`ChangedColumns` 已同时接受两种传法，
   但如果将来有人在 `before := *cfg` 之后又改了 `cfg` 的指针指向，
   会有问题。当前所有调用点都是安全的。

6. **PostgreSQL 未测**。本轮只用了 SQLite。
   新增的 SQL 都是标准 `NOT EXISTS` / `EXISTS` 子查询，理论上通用。

---

## 六、相关文档

- `skill-trash-and-orphans-delivery.md` —— 上一轮（Skill 回收站 / 会话更新 / 孤儿巡检）
- `workspace-member-check-delivery.md` —— 成员归属校验
- `api-contract.md` —— 补充保留期清理与孤儿清理接口
- `database.md` —— 迁移 12
- `feature-inventory-2026-12-23.md` —— 技术债清单已更新
