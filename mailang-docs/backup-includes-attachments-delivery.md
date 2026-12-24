# 附件纳入备份 · 交付说明

- **日期**：2026-12-24
- **对应缺口**：`attachment-vision-delivery.md` 边界 2「备份不含附件文件」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

上一轮交付图片上传时，我在「诚实说明」里写了这条：

> **备份不含附件文件**。备份只备 `.db`，图片在 `data/uploads/` 下。
> **这是现在的真实风险：用备份恢复后，历史消息里的图片会 404**。

这不是「将来可能出问题」，而是**恢复流程本身是残缺的**：

- 数据库里消息的 `part_type=image` part 还在（附件 id 也在）
- 但对应文件不存在
- 前端渲染时 `GET /attachments/:id` 全部 404

**这是最难发现的那种失败**：备份报了成功、恢复也报了成功，
但一半数据没了。用户只有在翻历史消息时才发现图片全是「图片不可用」。

---

## 二、设计

### 2.1 格式：tar.gz，库 + uploads/ 在同一个文件里

```
mailang-20261224-100322.tar.gz
├── mailang.db
└── uploads/
    └── 41/a6/41a6046d-....png
```

为什么是 tar.gz 而不是 zip：

- Go 标准库自带 `archive/tar` + `compress/gzip`，**不引任何依赖**
- 保留 Unix 权限（附件是 `0600`）
- 流式写入，不需要把整份数据读进内存

### 2.2 识别靠内容，不靠扩展名

恢复时先看 gzip 魔数（`1f 8b`）：

| 内容 | 处理 |
| --- | --- |
| gzip | 解归档（库 + 附件） |
| 不是 gzip | 当成老的纯 `.db` 备份 |

**为什么不用扩展名**：扩展名可以随便改，文件内容不能靠猜。
更重要的是——老备份（`.db` / `.db.enc`）能继续被**同一个恢复入口**处理，
用户不需要记住「哪个版本用哪种格式」。

### 2.3 有附件目录才打包

`SetUploadsDir()` 没设时，行为完全不变（还是纯 `.db`）。
这样：

- 没配附件目录的部署不会被强制改格式
- 测试与内部调用不受影响

但**生产装配必须设**（`app.go` 里已经设了 `cfg.UploadDir`）。

### 2.4 防 zip-slip

归档是**我们自己生成的**，但恢复时读的可能是别人给的备份文件。
不设防就变成任意文件写入（`../../etc/passwd`）。

所以解包时：

- 只接受以 `uploads/` 开头的成员
- 路径必须过 `safeRelPath()`：拒绝空、绝对路径、任何含 `..` 的路径段
- 未知成员**忽略**而不是报错（向前兼容：将来加别的成员不该让老版本失败）

### 2.5 临时文件不落系统 /tmp

精确到一处：解密归档时的临时文件放在**目标目录旁边**，不用 `os.CreateTemp("")`。

原因：有些 Linux 的 `/tmp` 是 **tmpfs（内存盘）**，
几百 MB 的归档会直接吃满 RAM。

### 2.6 恢复时的附件落点

| 场景 | 附件落到 |
| --- | --- |
| 恢复到生产库（不带 `--target`） | 配置的 `MAILANG_UPLOAD_DIR` |
| 恢复到旁路路径（`--target`） | `$(dirname target)/uploads` —— **不污染真实附件目录** |

第二条很重要：演练恢复时不该把生产的图片目录覆盖掉。

---

## 三、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/platform/backup/archive.go` | **新增**：`writeArchive`（tar.gz）、`extractArchive`、`addDirToTar`、`safeRelPath`、`isGzip` |
| `internal/platform/backup/archive_test.go` | **新增**：6 条测试 |
| `internal/platform/backup/backuper.go` | `SetUploadsDir`；有附件目录时产出 `.tar.gz`；`isBackupFileName` 认 4 种后缀 |
| `internal/platform/backup/restore.go` | 按内容判定归档；解包 db + uploads；临时文件放目标旁边；`Result`/`BackupInfo` 加 `Archived` / `RestoredUploads` |
| `internal/app/app.go` | `backuper.SetUploadsDir(cfg.UploadDir)` |
| `scripts/backup.sh` | 打包阶段（库 + uploads → tar.gz）；清理旧备份认 `.tar.gz` |
| `scripts/restore.sh` | 按 gzip 魔数识别归档、解包、附件落点选择、清理临时目录 |

**没有数据库迁移**——附件元数据表上一轮已经建了（迁移 13）。

---

## 四、验证

### 4.1 单元测试（6 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestArchiveBackupAndRestoreIncludesUploads` | 归档含库 + 附件；恢复到另一套路径后**附件内容一致**、库可读 |
| `TestBackupWithoutUploadsDirStaysPlainDB` | 没配附件目录 → 仍是纯 `.db`（老行为不变） |
| `TestRestoreAcceptsLegacyPlainDB` | **老的纯 .db 备份仍能恢复**（向后兼容） |
| `TestExtractRejectsPathTraversal` | 恶意归档 `uploads/../../../etc/passwd` 被拒 |
| `TestSafeRelPath` | 路径安全判定的 8 个用例 |
| `TestArchiveWorksWithEmptyUploads` | 一个附件都没有时，归档只有库，恢复仍成功 |

### 4.2 反向验证

| 退回的改动 | 失败的测试 |
| --- | --- |
| 去掉 `safeRelPath` 检查 | `TestExtractRejectsPathTraversal`（`path traversal must be rejected`） |
| 备份不打包附件 | `TestArchiveBackupAndRestoreIncludesUploads`（`should report archived`） |

### 4.3 端到端：后端进程内备份

```
上传一张图 → data/uploads/41/a6/41a6046d-....png

POST /maintenance/backup?confirm=1
→ path: ../backups/mailang-20261224-100322.tar.gz
   encrypted: false（dev 没配口令）
   size: 18569
```

归档成员：

```
$ tar -tzf backups/mailang-20261224-100322.tar.gz
mailang.db
uploads/41/a6/41a6046d-1740-4a2c-a225-ea6927d723fd.png
共 2 个成员
```

恢复到旁路路径：

```json
{ "encrypted": false, "size_bytes": 380928, "verified": true,
  "archived": true, "restored_uploads": 1 }
```

恢复出来的库：消息 6 条、附件行 1 条 —— 都能读。

### 4.4 端到端：shell 脚本（加密归档）

**备份**：

```
[backup] 备份 SQLite（WAL 在线备份）→ mailang-20261224-100354.db
[backup] 完整性 ok · 表数 16 · schema v13
[backup] 打包数据库 + 附件 → mailang-20261224-100354.tar.gz
[backup] 已打包（附件 1 个）
[backup] 加密备份 → mailang-20261224-100354.tar.gz.enc
[backup] 已加密（明文快照已删除）
[backup] 备份完成：mailang-20261224-100354.tar.gz.enc（40K）
```

目录里**只有加密文件 + sha256**，没有明文。

**恢复**：

```
[restore] 校验 sha256… / 校验和一致
[restore] 源备份已加密，先解密… / 解密完成
[restore] 检测到归档备份，解包中…
[restore] 附件已恢复：1 个文件 → /tmp/ml-arch-restore/uploads
[restore] 备份内容：表 16 张，会话 4 条
[restore] 已恢复到：/tmp/ml-arch-restore/restored.db
```

旁路目录里 `restored.db` + `uploads/41/a6/....png` 都在，
恢复出的库消息 6 条、附件行 1 条。**生产附件目录没被动过**。

### 4.5 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → 17 个包全绿
- 生产库回到原状：1 空间 / 3 Bot / 3 会话 / 6 消息 / 6 Skill / 附件 0 / 孤儿 0
- `data/uploads` 已清空，`/tmp` 无残留

---

## 五、诚实说明与已知边界

### 已验证

- 单元测试 + 2 组反向验证
- 后端进程内备份 + 恢复（归档含附件）
- shell 脚本备份 + 恢复（加密归档，加密路径与明文路径都验过）
- 向后兼容（老 `.db` 备份仍可恢复）
- zip-slip 防护

### 未验证 / 已知边界

1. **大归档没有测过**。验证用的附件只有一张 139 字节的图。
   上千张图片（几百 MB）时的行为——尤其是 gzip 压缩耗时、
   临时文件磁盘占用翻倍——**没有实测**。

2. **恢复时附件目录会被整体覆盖**（生产路径且 `--force` 时）。
   如果生产目录里有备份里没有的附件，那些文件会被清掉。
   这是刻意的（避免新旧混杂），但**没有做「合并」选项**。

3. **归档里的附件不做去重**。同一张图被多条消息引用时只存一份
   （因为附件 id 是唯一的），但如果用户重复上传同一张图，
   磁盘上有两份、归档里也有两份。`ai_attachment.sha256` 已经有索引，
   将来可以做「按 sha256 复用」，本轮没做。

4. **PostgreSQL 路径未实测**。`scripts/backup.sh` 的 PG 分支现在也会打包
   （`pg_dump` 产物 + uploads），但**没有真的用 PG 跑一遍**。

5. **备份不含 `MAILANG_SECRET_KEY`**。恢复到一个新环境时，
   如果密钥不同，库里存的 API Key 密文解不开。
   这是设计使然（密钥不该进备份），但运维要知道：
   **密钥必须与备份分开保管**。

6. **没有「只恢复数据库」的选项**。归档会把附件一起写回去。
   要单独恢复库，现在得手工 `tar -xzf` 只取 `mailang.db`。

7. **`List()` 的 `archived` 字段靠文件名判断**（含 `.tar.gz`），
   而 `Restore()` 靠内容判断。前者只用于列表展示，
   后者是真正的行为判定——这处不一致是刻意的（列表不该为每个文件读一遍内容），
   但值得知道。

---

## 六、相关文档

- `attachment-vision-delivery.md` —— 附件功能本身（本轮补的是它的边界 2）
- `backup-encryption-delivery.md` —— 备份加密（本轮在它之上加归档层）
- `backup-restore-delivery.md` —— 更早的备份/恢复脚本
- `api-contract.md` —— 第 12 章「维护与巡检」
- `.env.example` —— `MAILANG_UPLOAD_DIR` 的说明已注明「备份时要一起带上」
