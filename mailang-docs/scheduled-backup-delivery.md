# 定时备份交付记录

在进程内做定时备份，不依赖宿主 cron。

---

## 为什么不用宿主 cron

| 原因 | 说明 |
| --- | --- |
| 不跨平台 | macOS 用 launchd，Linux 用 crontab，写法不同 |
| Docker 里没有 | 容器内通常不装 cron |
| 生命周期脱节 | 服务停了备份还在跑；反之服务起来时备份没跟上 |

所以调度放在服务进程内，和 janitor 同一套模式：启动检查 + 周期执行 + 优雅退出。

---

## SQLite 用 `VACUUM INTO`，不是 `cp`

WAL 模式下直接复制主文件会丢掉未 checkpoint 的提交。`VACUUM INTO` 由 SQLite 自己完成一致快照，等价于 `.backup` 但不需要外部 `sqlite3` 进程——这点很重要：**服务本身不需要装 sqlite3 CLI**。

PostgreSQL 无法在进程内可靠转储（需要 `pg_dump`），因此**明确拒绝并提示改用脚本**，而不是做一个半成品：

```text
进程内备份仅支持 sqlite（当前驱动 postgres）；
PostgreSQL 请用 scripts/backup.sh 配合宿主定时任务
```

---

## 配置

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `MAILANG_BACKUP_INTERVAL_HOURS` | `24` | 间隔；`0` 关闭定时（手动仍可用） |
| `MAILANG_BACKUP_DIR` | `../backups` | 输出目录（相对 `mailang-server/`） |
| `MAILANG_BACKUP_KEEP` | `7` | 只保留最近 N 份 |

启动日志会说明当前策略：

```text
[mailang] 定时备份每 24 小时一次 → ../backups（保留 7 份）
```

---

## 关键行为：启动只在「过期」时补备份

`stale()` 判断最新备份是否已超过间隔。这样：

- 空目录首次启动 → 立刻备份一次
- 刚备份过又重启 → **不再重复备份**

实测：1 小时间隔下连续重启 3 次，只产生 1 个备份文件。这是刻意的——否则频繁重启会把备份目录刷满，把真正的历史挤掉。

---

## 接口

| 方法 | 路径 | 行为 |
| --- | --- | --- |
| POST | `/api/v1/maintenance/backup` | **默认 dry-run**，只返回目标路径 |
| POST | `/api/v1/maintenance/backup?confirm=1` | 真正备份，返回 size / sha256 / 被清理的旧文件 |

和 cleanup 一样，确认参数才动手。

---

## 验证

### 单测（新增 6 条）

| 用例 | 断言 |
| --- | --- |
| `TestBackupProducesVerifiedCopy` | 备份可打开、能查到原始数据、`.sha256` 与真实内容一致、**不留 `-wal`** |
| `TestBackupDryRunWritesNothing` | dry-run 报路径但目录仍为空 |
| `TestBackupPrunesOldFiles` | keep=2 时只剩 2 个，且**新备份没被误删** |
| `TestBackupRejectsNonSQLite` | postgres 明确报错并指向 `scripts/backup.sh` |
| `TestStartNoopWhenIntervalZero` | 间隔 0 时 Start 不启协程、stop 不 panic |
| `TestStaleDetection` | 无备份=过期；刚备份=不过期 |

### 端到端

```text
启动（空目录）→ 备份完成（启动）: mailang-20261223-152446.db（0.27 MB，sha256 aadff26010b7…）
dry-run       → 只报路径，目录无变化
confirm=1     → 生成文件，sha256 文件与真实内容逐字节一致
保留份数      → 预置 3 个旧备份 + 手动备份，removed=[old2, old1]，剩 2 份（keep=2）
```

### 全量

```bash
cd mailang-server && go test ./... -count=1   # 12 个包全绿（新增 backup）
```

---

## 我在验证中犯的一个错

第一次测「保留份数」时只设了 `MAILANG_BACKUP_DIR`，忘了 `MAILANG_BACKUP_KEEP`。默认是 7，4 个文件自然不会淘汰，我一度以为淘汰逻辑坏了。补上变量后立即正确。

教训：**验证清理逻辑时，必须确认阈值真的被设成想测的值**，否则「没删」会被误判成 bug。

---

## 仍未做

- **备份加密**：文件里含 API Key 密文与全部对话，落盘未加密
- **异地/对象存储**：只到本地目录，机器坏了会一起没
- **备份失败告警**：目前只写日志；没有通知渠道
- PostgreSQL 的进程内备份（需要 `pg_dump`，保持用脚本）
