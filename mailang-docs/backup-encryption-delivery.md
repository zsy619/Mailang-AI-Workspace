# 备份加密 · 交付说明

- **日期**：2026-07-24
- **对应缺口**：`gap-review-2026-12-24.md` P0-1「备份未加密」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

上一轮盘点把这条排在第一位，理由是：

> 它是唯一一个「**已经发生**的泄露路径」——其他项都是「将来多用户时才会成为漏洞」，
> 这项是**现在就成立**。

核实的事实：

```
grep -rn "encrypt|gpg|openssl|aes" internal/platform/backup/ scripts/   → 零命中
```

备份文件里是什么：

```
ai_message_part.content = '我们准备用 Go Hertz 做一个多 Bot 平台…'   ← 明文对话
ai_model_config.api_key_ciphertext = 'Z2s2P4LK2o8La9zLRSyIHsWm/Q9Sb5…'  ← 密文
```

**API Key 是密文（库里就是密文），但全部对话内容是明文。**
真正敏感的是对话——那才是泄露出去最要命的部分。

`backups/` 目录如果进了 git、被同步盘同步、或者随手发出去，全部对话就出去了。

---

## 二、设计

### 2.1 为什么用 AES-GCM

GCM 自带认证标签：密文被改动一个字节，解密就会失败。

这对备份特别重要——**「坏备份比没备份更危险」**，因为它会让人误以为安全。
CTR 模式没有这个性质（要另外配 HMAC）。

### 2.2 分块流式

备份动辄几百 MB，一次读进内存不可接受。
但 GCM 的 `Seal` 要求 plaintext 全部在手，不能直接拿来做流式。

所以用**分块独立加密**：

```
magic(8) | version(1) | prefix(8) | chunk*
chunk = plainLen(4) | ciphertext(plainLen + 16)
结尾用一个 plainLen=0 的块标记结束
```

每个块：

| 要素 | 作用 |
| --- | --- |
| `nonce = prefix(8) ‖ counter(4)` | 同文件内唯一；不同文件靠随机 prefix 区分 |
| `AAD = counter` | **防重排**：把第 3 块换到第 2 块的位置会认证失败 |
| 独立 GCM tag | 块被改动一个字节就发现 |
| 结尾标记 | **防截断**：少一块就读不到结尾 |

块大小 64KB —— 太小则 tag 开销占比高，太大则内存占用高。

### 2.3 明文快照必须删

备份流程是：

```
VACUUM INTO 明文快照 → 校验完整性 → 加密 → 删明文快照 → 写 sha256
```

**明文快照会在磁盘上短暂存在**（加密必须在快照之后做，否则拿不到一致快照），
但加密完成后立刻删除，窗口是一瞬间。

删不掉时**备份直接失败**——明文还在盘上却报告成功，是最坏的结果。

### 2.4 加密格式只有一处实现

shell 脚本如果自己用 `openssl` 重写一遍加密，两边的分块方式、nonce 构造、
结尾标记迟早会不一致，然后恢复时就会莫名其妙地失败。

所以加了 `mailang-server crypt` 子命令，脚本一律调用它：

```
mailang-server crypt encrypt <明文> <密文>
mailang-server crypt decrypt <密文> <明文>
mailang-server crypt is-encrypted <文件>     # 退出码 0/1
```

（第一版曾想用 `openssl enc` 实现脚本侧加密——但 `openssl enc` **根本不支持 GCM**，
这个方向走不通，改为共用二进制。）

### 2.5 不提供「不加密」这个选项

`NewFileCipher("")` 直接报错。想留明文备份是用户的自由，
但那是另一条路径（比如手动 `cp`），不该藏在默认路径里。

不过**开发环境**仍允许不加密（否则每个开发者都得先配一个口令），
这时会打一行警告日志。

---

## 三、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/platform/security/filecipher.go` | **新增**：`FileCipher`（分块 AES-GCM）、`IsEncryptedFile`、`EncryptedPath` |
| `internal/platform/security/filecipher_test.go` | **新增**：8 条测试 |
| `internal/platform/backup/backuper.go` | 备份时加密 + 删明文；`prune` / `stale` 认 `.db.enc`；`Result` 加 `Encrypted` |
| `internal/platform/backup/restore.go` | **新增**：`Restore`（解密 + 完整性校验）、`List`（备份列表） |
| `internal/platform/backup/encrypted_test.go` | **新增**：5 条测试 |
| `internal/config/config.go` | 新增 `MAILANG_BACKUP_PASSPHRASE`；**生产环境没配直接拒绝启动** |
| `internal/app/app.go` | 装配加密器；未配置时打警告 |
| `internal/router/router.go` | 新增 `GET /maintenance/backups`、`POST /maintenance/restore` |
| `cmd/api/main.go` | 新增 `crypt` 子命令（给脚本用） |
| `scripts/backup.sh` | 备份后加密 + 删明文；清理旧备份认 `.db.enc` |
| `scripts/restore.sh` | 校验 sha256 → 解密 → 校验 → 覆盖；清理解密临时文件 |
| `internal/config/config_test.go` | 生产配置加 `BackupPassphrase`；补 2 条测试 |

---

## 四、验证

### 4.1 单元测试（13 条新增）

**加密层（8 条）**：

| 测试 | 覆盖 |
| --- | --- |
| `TestFileCipherRoundTrip` | 加密→解密内容一致 |
| `TestEncryptedFileDoesNotLeakPlaintext` | **密文里不能出现明文**（连部分内容都不能） |
| `TestDecryptWithWrongPassphraseFails` | 口令错误必须失败，不能返回垃圾数据 |
| `TestTamperedCiphertextFails` | 改动一个字节 → 解密失败 |
| `TestTruncatedFileFails` | 截断必须被发现 |
| `TestReorderedChunksFail` | 块重排必须被发现（AAD 的作用） |
| `TestEmptyPassphraseRejected` | 空口令被拒绝 |
| `TestEmptyFileRoundTrip` / `TestIsEncryptedFile` / `TestEncryptedFilePermissions` / `TestEncryptFailureLeavesNoPartialFile` | 空文件、识别、权限 0600、失败不留半成品 |

**备份层（5 条）**：加密产物 + 明文被删 + 恢复出的库可用 + 未配置时明文 + 列表认加密。

### 4.2 测试抓到的真缺陷

**截断检测形同虚设**——第一版实现里，结尾标记的 **tag 没有被验证**：

```go
if plainLen == 0 {
    return out, nil     // ← 读到 len=0 就直接返回，tag 根本没检查
}
```

后果：砍掉备份文件尾部 10 字节，解密会「成功」返回一个**不完整的库**。
对备份来说这比失败更糟——用户以为恢复成功了。

修复：结尾标记也要过 GCM 认证。

**反向验证**：退回旧实现 → `TestTruncatedFileFails` FAIL
（`truncated file must fail`）。

### 4.3 端到端

**开发模式（无口令）**：

```
[mailang] 警告：未设置 MAILANG_BACKUP_PASSPHRASE，备份文件为明文（含全部对话内容）
encrypted: False  path: ../backups/mailang-20261224-085208.db
```

**配了口令**：

```
[mailang] 备份完成（启动）: mailang-20261224-085215.db.enc（0.34 MB，sha256 698de9fed601…）
encrypted: True  path: /tmp/ml-enc-backups/mailang-20261224-085219.db.enc
```

目录里**只有加密文件 + sha256**，没有明文：

```
-rw-------  mailang-20261224-085215.db.enc
-rw-r--r--  mailang-20261224-085215.db.enc.sha256
-rw-------  mailang-20261224-085219.db.enc
-rw-r--r--  mailang-20261224-085219.db.enc.sha256
```

**精确验证密文不含明文**（用真实对话内容做匹配，不是猜字节序列）：

```
真实对话片段: '我们准备用 Go Hertz 做一个多 Bot 平台，现在纠结是按 handler/service/'
mailang-…-085215.db.enc → 含真实对话明文: False
                       → 是 SQLite 明文吗: False
```

**恢复**：

```
POST /maintenance/restore → {encrypted: true, size_bytes: 352256, verified: true}
恢复出来的库 → 会话数: 3，Bot 数: 3，对话片段可读 ✅
```

**备份列表**：

```json
{ "name": "mailang-20261224-085219.db.enc", "size_bytes": 352412,
  "encrypted": true, "sha256": "21b5e1d3371d77ed…" }
```

**shell 脚本端到端**：

```
[backup] 备份 SQLite（WAL 在线备份）→ mailang-20261224-085237.db
[backup] 完整性 ok · 表数 15 · schema v12
[backup] 加密备份 → mailang-20261224-085237.db.enc
[backup] 已加密（明文快照已删除）
[backup] 备份完成：mailang-20261224-085237.db.enc（356K）

[restore] 校验 sha256… / 校验和一致
[restore] 源备份已加密，先解密… / 解密完成
[restore] 备份内容：表 15 张，会话 3 条
[restore] 已恢复到：/tmp/ml-script-restored.db
[restore] 复核：会话 3 条
```

解密临时文件已清理（`ls /tmp | grep mailang-dec` → 无残留）。

### 4.4 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → **16 个包全绿**（新增 `security` 包有测试了）

> 注：新增的生产环境校验**打破了一个既有测试**（`TestValidateAcceptsProperProductionConfig`
> 因为没设 `BackupPassphrase` 被拒）。已修正测试并补 2 条新用例
> （空口令被拒、短口令被拒）——这是正确的失败，不是回归。

---

## 五、诚实说明与已知边界

### 已验证

- 单元测试 + 反向验证（截断检测）
- 端到端：开发模式 / 加密模式 / 恢复 / 列表
- shell 脚本端到端（备份 + 恢复）
- 精确验证密文不含明文
- 全量回归

### 未验证 / 已知边界

1. **口令错了没法找回备份**。这是设计使然（对称加密），
   但运维要有心理准备：**口令和备份要分开保管**。
   当前没有「口令提示」或「口令找回」机制。

2. **口令没有绑定到具体备份**。用错口令解密会失败（GCM 认证），
   但错误信息只说「解密失败（口令错误或文件已损坏）」，
   区分不了这两种情况。

3. **明文快照在加密前短暂存在于磁盘**。窗口是一瞬间，
   但严格说不是零。彻底消除需要 SQLite 的加密扩展（SQLCipher），
   那是另一个量级的工程。

4. **进程内备份只支持 SQLite**（原本的限制，未变）。
   PostgreSQL 走 `scripts/backup.sh`，那条路径现在**也**支持加密了
   （脚本里加了同样的加密步骤）。

5. **没有 UI 入口**。备份列表与恢复接口有了（`GET /maintenance/backups`、
   `POST /maintenance/restore`），但「数据维护」页面还没接这两个接口。
   下一轮可以补。

6. **PostgreSQL 未测**。加密层与驱动无关（纯文件操作），
   但脚本路径的 PostgreSQL 分支没实测过加密。

7. **口令派生用的是 SHA-256，不是 HKDF/PBKDF2**。
   对高熵随机口令没问题；如果用户用低熵口令（比如一句短语），
   抗暴力破解能力弱。文档里应该建议用 `openssl rand -hex 24`。

---

## 六、相关文档

- `gap-review-2026-12-24.md` —— 本轮交付的来源（盘点）
- `optimization-backlog.md` —— F-12（审计日志）等条目状态
- `api-contract.md` —— 第 12 章「维护与巡检」
- `backup-restore-delivery.md` —— 更早的备份/恢复脚本交付
- `feature-inventory-2026-12-23.md` —— 技术债清单
