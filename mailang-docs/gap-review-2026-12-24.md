# 麦浪 AI Workspace · 功能缺口盘点（2026-12-24）

> 这份盘点**核实了代码事实**，不是凭印象列清单。
> 上一份盘点是 2026-12-23 的，此后交付了 5 轮（成员校验、Skill 回收站、
> 保留期清理、局部更新、孤儿清理 + UI）。本文档是那之后的重新核实。

---

## 零、先说方法与诚实边界

- 每一条都**实测过**（`grep` / 读代码 / 打接口），标注了核实方式。
- **没做用户访谈** —— 「哪些功能用户真的需要」我无从判断。
  这里的排序基于架构完整性与已知风险的推断。
- 工作量是估计，不是承诺。
- 我**没有**重跑完整浏览器回归 —— 上一轮刚跑过，本轮只做代码级核实。

---

## 一、当前状态快照

| 维度 | 事实 |
| --- | --- |
| 后端模块 | 10 个：`bootstrap bot chat conversation gateway identity models skill tools workspace` |
| 前端页面 | 12 个（Bot 3、对话 2、空间 2、设置 3、Skill 1、首页 1） |
| 后端路由 | 60 条（模块内）+ 6 条（`internal/router` 里的维护类） |
| 数据库迁移 | 12 个版本 |
| 后端测试 | 15 个包全绿 |
| 端到端 | 「发送 → SSE 流式 → 落库 → 刷新恢复 → 停止 → 重新生成 → 切模型」全部实测通过 |

**已交付 9 项 LoopForge 清单能力**（A1 A2 A4 A6 A7 A8 B1 B2），
A3 / B3 / B4 / B5 维持不做或搁置。

---

## 二、缺口清单（按「值不值得现在做」排序）

### P0 · 仍然存在，且会咬人

#### P0-1 备份未加密 ⭐ 唯一真正的安全项

> ✅ **已修复**（2026-07-24，见 `backup-encryption-delivery.md`）。
> 备份现在分块 AES-GCM 加密；生产环境没配 `MAILANG_BACKUP_PASSPHRASE` 直接拒绝启动。
> 下面是修复前的核实记录。

**核实**：`grep -rn "encrypt\|gcm\|cipher" internal/platform/backup/ scripts/` → **零命中**。

备份文件里是**全部对话 + API Key 密文**（密文本身不可逆，但对话内容是明文）。
备份目录默认在项目根的 `backups/`，如果这个目录进了 git 或被同步盘同步，
等于把全部对话扩散出去。

**为什么排第一**：这是唯一一个「**已经发生**的泄露路径」——
其他项都是「将来多用户时才会成为漏洞」，这项是**现在就成立**。

**工作量**：1 天。
- 已有 `internal/platform/security.Cipher`（AES-GCM），API Key 就在用它。
- 备份时加密、恢复时解密，`scripts/backup.sh` / `restore.sh` 同步改。
- 需要一个「密钥从哪来」的决策：`MAILANG_SECRET_KEY` 派生？独立环境变量？

**核实补充**（实测库里的内容）：

```
ai_message_part.part_type='text', content='我们准备用 Go Hertz 做一个多 Bot 平台…'
ai_model_config.api_key_ciphertext='Z2s2P4LK2o8La9zLRSyIHsWm/Q9Sb5UFg…'  ← 密文
```

所以备份里的**全部对话内容是明文**，API Key 是密文。
**真正敏感的是对话**——那才是泄露出去最要命的部分。

`scripts/backup.sh` 也**完全没有加密**（`grep "encrypt|gpg|openssl|aes"` → 零命中），
它只是用 `sqlite3 .backup` 做一致性快照 + `PRAGMA integrity_check` 校验。

**加密要一起改三处**：
`internal/platform/backup/`（进程内备份）、`scripts/backup.sh`、`scripts/restore.sh`。

#### P0-2 附件上传与 Vision 链路

> ✅ **已修复**（2026-12-24，见 `attachment-vision-delivery.md`）。
> 上传接口 + 本地存储 + image part + 两协议多模态组装全部落地。
> 下面是修复前的核实记录。

**核实**：
- `grep -rn "multipart\|FormFile" internal/` → **零命中**
- `grep -rn 'PartType:\s*"' internal/` → 只有 `"text"`
- `grep -rn "Vision" internal/` → 只有 `types.go` 的能力标志位与 `models/service.go` 的解析，**没有任何路由逻辑**

`ai_message_part.part_type` 的取值集合里定义了 `file` / `image`，
但**没有任何地方写入这两种**。`ai_model.capabilities` 的 `vision` 标志位
只被解析、不被使用。

**后果**：用户发不了图片，Bot 看不见图。
这与「多模态 AI 工作台」的定位直接冲突。

**工作量**：2–3 天。上传接口 + 本地磁盘存储（先不上 MinIO/S3）+ part 写入 +
视觉消息组装（`gateway` 要把 image part 转成各协议的多模态格式）。

**难点**：三种协议的图片格式不同（OpenAI `image_url` / Anthropic `source` / Gemini `inline_data`），
需要三个适配器都改。

#### P0-3 Anthropic 非流式会**丢弃**工具调用

**核实**（这一条我先写错了，读代码后更正）：

- `newRequest()` 会把 `req.Tools` 放进请求体 —— **两条路径共用**，
  所以「非流式不发 Tools」是错的。
- 真正的问题在**响应解析**：`Chat()` 只取 `c.Type == "text"` 的内容，
  **`tool_use` 块被直接丢掉**。
- 流式路径有完整的 `tool_use` 处理（`content_block_start` → 工具调用 → 结果回传）。

**后果**：`POST /conversations/:id/messages`（非流式）走 `Chat()`，
所以**走非流式接口时，Bot 的工具调用会「发出但拿不到结果」**——
模型返回了 tool_use 块，但被丢弃，模型看不到工具输出，
拿到的只是一段空文本。

**这比「不支持工具」更隐蔽**：不是报错，是**静默失效**。

**工作量**：小（半天）。把流式路径的 `tool_use` 解析搬过来。

---

### P1 · 价值明确，但可以排后

#### P1-1 多用户与权限（最大的结构性缺口）

**核实**：
- `identity.Service` 只有 `DefaultUser(ctx)` —— 返回**最早创建的用户**，不区分 token
- `sys_workspace_member.role` 硬编码 `"owner"`（两处）
- 鉴权是**单一静态 token**（`MAILANG_AUTH_TOKEN`）

**上一轮已补的**：workspace 成员归属校验（改 header 会被 403 拒）。
**但身份本身没变** —— 所有请求还是同一个用户。

**所以这条的准确描述是**：安全边界已经铺好（`UserResolver` 接口就位），
但**多用户本身还不存在**。要真正落地需要：
按用户签发 token、成员邀请接口、RBAC。

**工作量**：5–8 天。

#### P1-2 审计日志

**核实**：`ls internal/modules/` → **无 audit 模块**，无 `ai_audit_log` 表。

现有能查到的痕迹：
- `ai_bot_revision.created_by` —— 但 `actorID()` 在没接入 actor 时**返回空串**
- `ai_message.reviewed_by` —— 单用户下也是空串

**为什么现在需要**：一旦有第二个用户，「谁改了这个 Bot」「谁采纳了这条回答」
必须可查。否则出了事没法定位。

**工作量**：中（2–3 天）。

#### P1-3 A5 需求实体（成本归集维度）

**核实**：`conversation/cost.go` 只有 `conversationCosts(db, conversationIDs)` ——
**只能按会话聚合**，没有按 workspace / bot / model 聚合。

现在能看到单条消息的成本（`cost_micros` 快照）和单次会话的成本，
但看不到「这个空间这个月花了多少」「这个 Bot 占了大头」。

**工作量**：2 天。

#### P1-4 Provider 故障切换与重试

**核实**：`ls internal/modules/gateway/middleware` → **目录不存在**；
`grep "retry\|failover" internal/modules/gateway/` → 零命中。

一次供应商 500 就整次请求失败。生产环境这是硬伤。

**工作量**：中（1–2 天）。需要在 gateway 层加 middleware，不是每个 provider 各自处理。

---

### P2 · 结构性，需要前置条件

#### P2-1 B5 定时任务

LoopForge 清单里 B5 是「定时任务」——Bot 按 cron 触发。
**没有实现**。工作量 3 天，且**依赖 P1-1**（定时任务要按用户/空间隔离）。

#### P2-2 知识库 / RAG

**核实**：`ls internal/modules/knowledge` → **不存在**。
`ai_document_chunk` 表不存在。`embedding` 只出现在 `ai_model.capabilities` 的注释里。

工作量 5–8 天。要做就得做完整：文档解析 → 分块 → 向量化 → 检索 → 引用回填。

#### P2-3 手动触发 janitor + 备份历史列表

上一轮交付文档里列的两条边界：
- 定时清洁任务页面只能**只读展示**，不能手动跑
- 备份看不到「已经有哪些备份」

工作量小（半天）。

---

### P3 · 明确不做或搁置

| 项 | 理由 |
| --- | --- |
| **A3 / B3 / B4** | LoopForge 清单里的，之前的盘点已定「维持不做 / 搁置」 |
| **Gemini 适配器** | `gateway_test.go:76` 明确断言 `reg.Get("gemini")` 应当失败。要做工作量「大」，且没有真实 API Key 可测 |
| **agent 模块** | `chat` 模块事实上承担了 agent 角色（工具循环在里面）。不是缺口，是文档与代码对不上 |
| **多副本分布式锁** | 单副本部署下没意义。做的时候要配 advisory lock |
| **Bot 版本上限 / 命名** | `ai_bot_revision` 无清理策略。但版本只在配置变更时产生，频率低，暂不急 |
| **驳回原因结构化** | `review_note` 是自由文本。要做标签体系，但单用户下「为什么驳回」不需要检索 |

---

## 三、上一份盘点里已修的（避免重复劳动）

| 项 | 修复文档 |
| --- | --- |
| workspace 成员归属校验 | `workspace-member-check-delivery.md` |
| Skill 回收站 | `skill-trash-and-orphans-delivery.md` |
| 会话更新的丢失更新 | `skill-trash-and-orphans-delivery.md` |
| 孤儿行巡检接口 | `skill-trash-and-orphans-delivery.md` |
| Skill 回收站保留期清理 | `retention-partial-update-orphan-cleanup-delivery.md` |
| 8 处 `Save(整行)` → 局部更新 | `retention-partial-update-orphan-cleanup-delivery.md` |
| 孤儿行清理接口 | `retention-partial-update-orphan-cleanup-delivery.md` |
| 备份/清理 UI 入口 | `maintenance-ui-delivery.md` |
| `PUT /bots/:id` 覆盖语义 | `partial-update-delivery.md` |
| 删空间漏清 Skill / 绑定 / 版本 | `workspace-delete-cleanup-delivery.md` |
| Bot 版本快照（全新库也拍 v1） | `bot-revision-delivery.md` |

---

## 四、建议顺序

**先堵唯一真正在漏的那条（P0-1 备份加密），再做最有产品价值的那条（P0-2 附件 + Vision）**。

| 顺序 | 项 | 理由 | 工作量 |
| --- | --- | --- | --- |
| 1 | ~~**备份加密**~~ | ✅ 已修复（`backup-encryption-delivery.md`） | — |
| 2 | ~~**附件上传 + Vision**~~ | ✅ 已修复（`attachment-vision-delivery.md`） | — |
| 2.5 | ~~备份含附件目录~~ | ✅ 已修复（`backup-includes-attachments-delivery.md`） | — |
| 3 | Anthropic 非流式工具 | 半天修好一个功能失效 | 半天 |
| 4 | Provider 重试 | 生产环境硬伤 | 1–2 天 |
| 5 | A5 成本归集 | 看得清才管得住 | 2 天 |
| 6 | 审计日志 | 多用户的前置 | 2–3 天 |
| 7 | 多用户与权限 | 结构性，工作量最大 | 5–8 天 |
| 8 | B5 定时任务 | 依赖 7 | 3 天 |
| 9 | 知识库 / RAG | 工作量最大 | 5–8 天 |
| — | A3 / B3 / B4 / Gemini 适配器 | 维持不做 | — |

---

## 五、这一轮盘点**没有**发现的东西

诚实起见，明确说明我**看过但确认没问题**的：

| 检查 | 结论 |
| --- | --- |
| 孤儿行 | 巡检接口 + 清理接口都有，生产库 0 孤儿 |
| 局部更新 | `grep "\.Save("` 零命中，8 处都改完了 |
| 路由冲突 | Hertz 会静默丢弃冲突路由；6 条 Skill 回收站路由启动时逐条实测过 |
| 前端数据串空间 | 浏览器实测切空间后 Bot / 会话列表全对 |
| 事务原子性 | 跨表写入都在同一事务（SQLite 会 `database is locked`） |
| 时间与 ID | 全 UTC，主键全 UUID |

---

## 六、相关文档

- `roadmap.md` —— 阶段性目标
- `optimization-backlog.md` —— 132 条唯一项 backlog（本文档不重复条目）
- `feature-inventory-2026-12-23.md` —— 上一份盘点（部分内容已被本份取代）
- `api-contract.md` —— 接口契约
