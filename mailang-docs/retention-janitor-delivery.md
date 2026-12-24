# 保留期清理任务交付记录

新增后台数据清洁（Janitor），把「软删除数据永久保留、磁盘只增不减」这个缺口补上，并顺手清掉了回归里发现的 11 条孤儿 run。

---

## 三件事，按不可逆程度排序

| # | 处理对象 | 是否动用户内容 | 默认策略 |
| --- | --- | --- | --- |
| 1 | **孤儿 run**（`conversation_id` 已不存在） | 否 | 总是清理 |
| 2 | **僵尸消息**（卡在 streaming/pending 且静默 > 2 分钟） | 否，只改状态为 failed 并保留内容 | 总是处理 |
| 3 | **过期回收站**（软删除超过保留期） | **是，销毁** | 30 天，可用 0 关闭 |

排序原则：越不可逆的越靠后、越保守、越需要显式确认。

---

## 配置

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `MAILANG_TRASH_RETENTION_DAYS` | `30` | 回收站保留天数；**`0` 表示关闭**该清理（前两项仍生效） |

非法值（如 `abc`）回落默认值而不是崩溃。启动日志会明确打印当前策略：

```text
[mailang] 回收站保留 30 天，超期自动清理
```

---

## 接口

| 方法 | 路径 | 行为 |
| --- | --- | --- |
| GET | `/api/v1/maintenance/stats` | 只统计：各自会被处理多少条 |
| POST | `/api/v1/maintenance/cleanup` | **默认 dry-run**，只返回统计 |
| POST | `/api/v1/maintenance/cleanup?confirm=1` | 真正执行 |

需要确认参数才动手，是为了让「点错按钮」不会销毁数据。这也是我给自己的约束——上一轮误删就是缺少这一步。

---

## 调度

- 启动时先跑一次：崩溃残留的僵尸消息与孤儿 run 不该等到 6 小时后
- 之后每 6 小时一次
- 优雅退出时停止协程（`app.go` 里用 `defer stopJanitor()` 修掉 vet 报的 context 泄漏告警）
- 只有真的处理了数据才打日志，避免每 6 小时刷一行「无事可做」

---

## 验证

### 单测（新增 5 条，`janitor_test.go`）

| 用例 | 断言 |
| --- | --- |
| `TestJanitorRemovesOrphanRuns` | 孤儿 run 被删，指向真实会话的 run 保留 |
| `TestJanitorPurgesOnlyExpiredTrash` | 40 天前删的销毁（含消息/part/run）；**3 天前删的与在用的完好** |
| `TestJanitorDryRunChangesNothing` | dry-run 报出数字但一行不改 |
| `TestJanitorRetentionZeroDisablesTrashPurge` | 保留期 0 时不动回收站，孤儿仍清 |
| `TestJanitorReclaimsZombieMessages` | 静默 10 分钟的 streaming 回收为 failed（带原因）；**刚生成的与已完成的都不动** |

### 端到端

```text
启动日志：数据清洁完成（启动）: 孤儿 run=11，僵尸消息=0，过期回收站=0
  → 回归报告里那 11 条孤儿被自动清掉

造一条 40 天前删的会话（含消息与 part）：
  1) dry-run    → expired_trash=1，数据库仍是 1 行
  2) confirm=1  → purged_messages=1 / purged_parts=1，残留 0 行
  3) 再来一次    → 全 0（空操作）
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./... -count=1   # 11 个包全绿（新增 maintenance）
```

退出验证：`SIGTERM` 后日志 `已退出`，重启后无待清理项（不再需要清洁）。

---

## 数据状态

```text
bots=3 / live=3 / trash=0 / msgs=6 / runs=0 / orphans=0
```

`runs=0` 是正常结果：孤儿被清，剩余会话都是种子数据（种子不产生 run）。

---

## 风险与取舍

- **回收站数据现在会被真正删除**。这是「删除」应有的最终语义；但如果你希望无限保留，把 `MAILANG_TRASH_RETENTION_DAYS` 设为 `0` 即可，不会有人替你删。
- 清理不可逆，**没有备份**。生产环境应配合数据库定期备份——这一点项目里还没有，属于部署层待办。
- 后台任务只有单进程内定时器，多副本部署会各自跑一遍（幂等，但会有重复日志）。真要严格单例需要分布式锁，当前规模不值当。
