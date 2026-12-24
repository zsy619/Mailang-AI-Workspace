# 功能盘点 · 2026-12-23

> ⚠️ **这份盘点已被部分取代**。2026-12-24 之后的交付（成员校验、Skill 回收站、
> 保留期清理、局部更新、孤儿清理 + UI）关闭了本文档里的多项缺口。
> **当前状态看 [gap-review-2026-12-24.md](gap-review-2026-12-24.md)**。
> 本文档保留作为「当时判断」的记录。

> 本文只写**核实过的**事实。每条都标了核实方式，不靠记忆。

---

## 一、一句话现状

LoopForge 清单 13 项里**已交付 9 项**，剩 4 项中 3 项明确不做、1 项建议搁置。
平台基础能力（工具调用、Skill、版本化、审核、成本、备份、回收站）已经齐了。
**真正的缺口不在 LoopForge 清单里，而在「产品化」这一层**：
多用户/权限、附件与多模态、知识库/RAG、审计日志——这四块是「工作台」与「玩具」的分界线。

---

## 二、LoopForge 清单剩余 4 项（逐项核实）

### A3 · Script 节点 —— 不做（安全边界）

**核实**：`internal/modules/skill/` 只有 `kind=prompt` / `kind=tool`，
无 `kind=script`；无任何脚本执行代码。

**不做的理由**（维持原判断）：执行脚本需要沙箱 + 命令白名单。
在没有沙箱时给模型「跑命令」能力，等于把宿主机交出去。
`skill.go` 的包注释里写明了这条边界，是有意为之，不是遗漏。

**如果将来要做**：需要一个真正的容器隔离层（gVisor / Firecracker / 独立 VM），
不是加个 `exec.Command` 就完事。工作量 3–5 天 + 沙箱基础设施。

### A5 · 需求（Requirement）作为一等实体 —— 可做，2 天

**核实**：`grep -rln "requirement" internal/` 无结果，无 `ai_requirement` 表。

**价值**：解决「聊了一堆但不知道在交付什么」；也是成本归集的天然维度。
**前置**：无。

### B3 · 条件路由 —— 建议继续搁置

**核实**：`internal/modules/chat/` 无路由逻辑，只有单轮工具调用循环。

**原判断维持**：LoopForge 的条件路由建立在「多步 Agent」之上。
麦浪现在是「单轮 + 最多 4 轮工具循环」，还没有节点级的编排概念，
路由没有可路由的东西。等真的有多步编排时再评估。

### B4 · 自进化 / RSI —— 明确搁置

**核实**：`ai_bot_revision` 已就绪（A6 交付），`ai_run` 有完整观测（A1 交付），
**但缺「足量样本」这个真正的门槛**。

**诚实判断不变**：RSI 需要同一 SOP 重复运行几十次才有统计意义。
麦浪一个 Bot 一天可能只聊 3 次，回放验证只会产出噪音。
**等有定时任务（B5）或团队协作后再说。**

### B5 · 定时任务 —— 可做，3 天

**核实**：`internal/modules/` 下无 `schedule` 模块；无 cron 解析器；
`ai_schedule_job` 表不存在。

**前置**：A1（运行记录 ✅）+ 一个 cron 解析器。
**注意**：LoopForge 的身份安全设计必须照抄——**请求里的 `runAsUserId` 一律不认**，
身份只由服务端根据任务配置决定。

---

## 三、清单外、但更该做的功能（按价值排序）

这几项不在 LoopForge 清单里，是「工作台」与「单用户玩具」的分界线。

### 1. 多用户与权限 —— 最大的结构性缺口

**核实**：
- `internal/modules/workspace/service.go` 里建成员时**硬编码 `Role: "owner"`**（两处）
- 无 RBAC、无 permission 概念
- `identity` 模块只有「默认用户」——`DefaultUser(ctx)` 返回单用户
- 鉴权是**单一静态 token**（`config.DevAuthToken`），不是按用户签发

**这意味着什么**：现在是「一个 token = 所有人」。团队一起用麦浪，
所有人共享同一个身份、同一份数据边界。`sys_workspace_member` 表和
`X-Workspace-Id` 头只是预留了位置，没有真正的归属校验。

**归属校验到底缺在哪（已实测）**：

我建了一个第二个空间，用空间 2 的 header 去读空间 1 的资源：

| 检查 | 结果 |
| --- | --- |
| 读空间 1 的 Bot（`/bots/:id`） | ✅ 404（**资源级隔离是有的**） |
| 读空间 1 的会话（`/conversations/:id`） | ✅ 404 |
| 列空间 2 的 Bot / 会话 | ✅ 只返回空间 2 的（0 条） |
| 列空间 2 的 model-configs / skills | ✅ 只返回空间 2 的 |

**所以资源级的 workspace 隔离是实打实存在的**——我在盘点初稿里写「不校验归属」
是不准确的，已修正。

**真正的缺口是「成员关系」这一层**：
`workspace.Resolve(ctx, id)` 直接拿 header 里的 id 去查表，
**不检查请求者是否属于该空间**。实测：拿空间 2 的 header 改成空间 1 的 id，
就能读到空间 1 的 3 个 Bot。

> ✅ **已修复（2026-12-23，见 `workspace-member-check-delivery.md`）**：
> `workspace.Current()` 现在做成员归属校验，跨空间访问返回 403。
> 同时修掉两处会击穿校验的配套缺口：
> `EnsureOwnerMember` 不再无条件自动入组；`skill` handler 不再吞掉空间解析错误
> （它会退化成「不隔离」）。
> **但注意**：身份本身仍是单一静态 token，`UserResolver` 永远返回同一个用户，
> 所以多用户场景要真正落地仍需「按用户签发 token」。

**为什么现在不可利用**：当前只有一个真实用户（`count(distinct user_id) = 1`），
两个空间的 owner 都是同一个人，改 header 等于没改。

**为什么将来会变成漏洞**：一旦有第二个用户（多用户/团队场景），
他能改一个 header 就读到别人的空间。**这是一个等着被触发的问题，不是现在的漏洞。**

**工作量**：大（5–8 天）。要动的是：按用户签发 token、成员邀请、
角色权限、workspace 成员归属校验（当前 `workspaceID` 校验只看 header 里的 id）。

> **这条我建议优先于其他所有项。** 它是安全边界，不是功能增强。

### 2. 附件上传与多模态 —— 已定义未实现

**核实**：
- `ai_message_part.part_type` 的取值集合含 `file` / `image`
- 但 `chat/service.go` 里**没有任何地方写入**这两种 part_type
- 无 multipart 上传接口
- `ai_model.capabilities` 有 `vision` 标志位，但 gateway 的视觉能力路由没实现

**工作量**：中（2–3 天）：上传接口 + 对象存储（本地磁盘也行）+ part 写入 +
视觉消息组装。

### 3. 知识库 / RAG —— P2 规划中，未开始

**核实**：
- **无 `knowledge` 模块**（尽管 `AGENTS.md` 的模块清单里列了它）
- `ai_document_chunk` 表不存在
- `embedding` 只出现在 `ai_model.capabilities` 的注释里，无调用
- `internal/modules/gateway/idle.go` 是个占位文件

**工作量**：大（5–8 天）：文档解析、分块、向量化、检索、引用回填。

### 4. 审计日志 —— 无

**核实**：无 `audit` 模块，无 `ai_audit_log` 表。

**什么时候需要**：一旦有第 1 项（多用户），「谁改了这个 Bot、谁采纳了这条回答」
就必须是可查的。现在只有 `review_note` 和 `ai_bot_revision.created_by`（后者还是空的）。

### 5. `agent` 模块 —— 无

**核实**：`internal/modules/` 下没有 `agent` 包，尽管 `AGENTS.md` 列了它。
当前「Agent 能力」散落在 `chat/service.go` 的工具循环里。

> 这不算缺口——`chat` 模块事实上承担了 agent 的角色。
> 只是架构文档与代码对不上，要么补文档，要么真的拆模块。

---

## 四、技术债清单逐项复核（全部仍然存在）

| 项 | 核实结果 | 工作量 |
| --- | --- | --- |
| **Skill 回收站无保留期清理** | ✅ **已修复**（2026-12-23，见 `retention-partial-update-orphan-cleanup-delivery.md`）。Skill 回收站现在与会话共用 `MAILANG_TRASH_RETENTION_DAYS` | — |
| **备份未加密** | ✅ **已修复**（2026-07-24，见 `backup-encryption-delivery.md`）。备份现在分块 AES-GCM 加密；生产必须配 `MAILANG_BACKUP_PASSPHRASE`，否则拒绝启动 | — |
| **驳回原因未结构化** | `review.go:74` 只写 `review_note` 字符串，无标签体系 | 小 |
| **Anthropic 非流式不支持工具** | `anthropic.go` 的 `Chat()` 里无 `Tools` 处理（只有流式路径有） | 小 |
| **`tool_result` 未用 `is_error`** | `anthropic.go` 里搜不到 `is_error` / `IsError` | 小 |
| **Gemini 适配器不存在** | `internal/modules/gateway/` 下只有 mock / openai / anthropic / idle。`gateway_test.go:76` 明确断言 `reg.Get("gemini")` 应当失败 | 大 |
| **PUT /bots/:id 全量覆盖语义** | ✅ **已修复**（2026-12-23 改为部分更新，见 `partial-update-delivery.md`）。字符串字段改指针型：未传 = 不动，显式传空串 = 清空 | — |
| **备份/清理无 UI 入口** | ✅ **已修复**（2026-12-24，见 `maintenance-ui-delivery.md`）。新页面 `/settings/maintenance`：孤儿行巡检 + 定时清洁任务 + 手动备份 | — |
| **多副本无分布式锁** | `maintenance/` 与 `backup/` 里无 advisory lock / 租约。多副本时 janitor 与 backuper 各跑一遍（幂等但日志重复） | 中 |
| **Bot 版本无上限/不能命名** | `ai_bot_revision` 无清理策略，无版本备注字段 | 小 |
| **删 Bot 不删版本** | ✅ **已修复**（2026-12-23，上一轮的 `workspace-delete-cleanup-delivery.md`）。Bot 硬删除时连带清 `ai_bot_skill` / `ai_bot_revision` | — |
| **删空间漏清 Skill 与版本** | ✅ **已修复**（2026-12-23，见 `workspace-delete-cleanup-delivery.md`）。删空间现在会连带清 `ai_skill` / `ai_bot_skill` / `ai_bot_revision` / `ai_run`；删 Bot 也会清绑定与版本 | — |

---

## 五、已交付能力的现状（供对照）

9 项 LoopForge 清单已交付，对应 19 份交付文档：

```
A1 运行观测化        A2 运行详情抽屉     A4 人工验收
A6 Bot 版本化        A7 bootstrap 聚合   A8 成本折算
B1 工具调用          B2 可执行 Skill
```

另有清单外的自有增强：

```
会话软删除 + 回收站 + 恢复 + 彻底删除
Bot 硬删除
保留期清理任务（janitor）
孤儿行巡检接口（GET /maintenance/orphans，只读）
备份脚本 + 恢复脚本 + 进程内定时备份
Anthropic 协议工具调用
Skill 的创建/编辑/删除 UI + 工作空间隔离 + Bot 绑定
Skill 回收站（软删除 + 恢复 + 彻底删除 + 清空）
模型价格修改
驳回原因输入
```

---

## 六、建议的下一步顺序

**先做安全边界，再做功能**：

| 优先级 | 项 | 理由 | 工作量 |
| --- | --- | --- | --- |
| **P0** | 修 `PUT /bots/:id` 的覆盖语义 | ✅ 已修复（`partial-update-delivery.md`） | — |
| **P0** | workspace 成员归属校验 | ✅ **已修复**（2026-12-23，见 `workspace-member-check-delivery.md`）。改 header 现在会被 403 拒；`EnsureOwnerMember` 不再自动入组；`/bootstrap` 也过校验 | — |
| **P0** | 删空间漏清 `ai_skill` / `ai_bot_skill` / `ai_bot_revision` | ✅ 已修复（`workspace-delete-cleanup-delivery.md`） | — |
| P1 | 备份加密 | 备份文件里是全部对话 + API Key 密文 | 1 天 |
| P1 | 附件上传 + 视觉链路 | `part_type` 已定义，接上就能用 | 2–3 天 |
| P1 | A5 需求实体 | 成本归集维度，解「在交付什么」的问题 | 2 天 |
| P2 | B5 定时任务 | 解锁 B4 RSI 的前置条件 | 3 天 |
| P2 | 备份/清理 UI + 分布式锁 | 运维可操作性 | 2 天 |
| P2 | 手动触发 janitor + 备份历史列表 | 清洁任务只读展示，不能手动跑；备份看不到已有哪些 | 小 |
| P2 | 多用户与权限 | 团队协作的前提，工作量最大 | 5–8 天 |
| P3 | 知识库 / RAG | P2 规划 | 5–8 天 |
| — | A3 / B3 / B4 | 维持不做 / 搁置 | — |

### 本轮已完成的三项（2026-12-23，见 `skill-trash-and-orphans-delivery.md`）

| 项 | 结果 |
| --- | --- |
| **Skill 回收站** | ✅ 已交付。软删除 + 恢复 + 彻底删除 + 清空；软删除保留 Bot 绑定（恢复后原样回来），但不再注入提示词 |
| **会话更新语义** | ⚠️ **前提被推翻**：`conversation.UpdateInput` 本来就是指针型，「未传 = 不动」一直成立。真正修的是 `Save(整行)` 导致的**丢失更新**（与发消息时的 `TouchConversation` 交错，预览会被盖回旧值） |
| **孤儿行巡检接口** | ✅ 已交付。`GET /maintenance/orphans`，只读，12 类关联，带可复现 SQL |

### 2026-12-23 第二轮：三条边界的收尾

| 项 | 结果 |
| --- | --- |
| **Skill 回收站保留期清理** | ✅ 已交付。与会话共用 `MAILANG_TRASH_RETENTION_DAYS`；清理时连 Bot 绑定一起清 |
| **剩余 8 处 `Save()` 改局部更新** | ✅ 已交付。新增 `dbhelper.ChangedColumns`（用 Gorm 的命名规则算变化列）；`grep "\.Save("` 现在零命中 |
| **孤儿行清理接口** | ✅ 已交付。`POST /maintenance/orphans/cleanup`（默认试运行）；判定是**传递闭包**——父行会被删时子行也算孤儿，否则清理完还是脏的 |

---

## 七、诚实说明

- 这份盘点核对了**代码事实**，但没做用户访谈——「哪些功能用户真的需要」我无从判断，
  这里的排序是基于架构完整性与已知风险的推断。
- 工作量是估计，不是承诺。
- 上一轮回归发现的「全新库 Bot 无版本快照」已修复，
  但**同类问题还可能有**——这类「迁移与种子顺序」的问题只有真正演练才能发现。
- **盘点初稿有一处不准确并已修正**：初稿写「workspace 归属不校验，是越权口子」。
  实测后发现**资源级隔离是存在的**（跨空间读 Bot/会话都正确 404）。
  真正缺的是「成员关系」这一层——单用户下不可利用，多用户下才会成为漏洞。
  修正后的结论反而更准确：这是一个**等着被触发**的问题，不是现在的漏洞。
- **盘点过程中又实测出一个新缺口**：删工作空间时漏清 `ai_skill` / `ai_bot_skill` /
  `ai_bot_revision`，导致 Skill 变成看不见的孤儿行。已加进 P0 清单，
  我自己造的那 6 条孤儿已清理。
- **成员归属校验已修复，但不要误读成「多用户已支持」**：本轮只铺好了校验逻辑
  （`UserResolver` 接口 + 成员判定），身份仍是单一静态 token，
  所有请求都是同一个用户。真正的多用户还需要：按用户签发 token、
  成员邀请接口、角色权限（`sys_workspace_member.role` 目前硬编码 `owner`）。
