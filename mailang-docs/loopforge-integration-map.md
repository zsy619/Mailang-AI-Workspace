# LoopForge → 麦浪 AI Workspace · 可集成功能评估

> 评估时间：2026-12-23 · 基线：麦浪 AI Workspace 当前代码（9,581 行）
> 前置结论全部来自实际 grep，不是凭印象。

---

## 0. 现状核对（决定"能不能接"的前提）

| 事实 | 证据 | 含义 |
| --- | --- | --- |
| 只有 **8 个业务模块** | `internal/modules/` = bot, chat, conversation, gateway, identity, models, skill, workspace | 无 agent / run / tool / approval 任何模块 |
| 只有 **11 张表** | `ai_bot, ai_conversation, ai_message, ai_message_part, ai_provider, ai_model, ai_model_config, ai_skill, sys_user, sys_workspace, sys_workspace_member` | 无 `ai_agent_run` / `ai_tool_call` / 审批表 |
| **`skill` 模块是空壳** | 72 行，`Service` 只有一个 `List()` | 现在只是"能力目录"，不执行任何东西 |
| **`bot.allow_tools` 是死字段** | 仅出现在 DTO/Input/model，`chat` 服务从不读取 | UI 上有开关，后端行为不变 |
| **`ToolCalling` 只是标签** | `gateway/types.go:19` 的 `Capabilities.ToolCalling`，适配器不发 `tools` 参数 | 没有真正的工具调用 |
| 消息已经是 **Message + Part** | `part_type ∈ {text, thinking, tool_call, tool_result, file, image, code}`（前端已定义） | **这是最大的有利条件**：接工具调用不需要改表 |

**一句话**：麦浪现在是一条**单向的"问 → 答"管道**；LoopForge 是一台**有门禁、有产物、可重跑、能自我进化的编排机**。两者之间的差距集中在"工具执行 + 审批 + 运行记录"这三层，而这三层恰好可以分步接入，不需要重写。

---

## 1. 三层筛选标准

- **A 类（可直接接）**：只需新增模块/表，不动现有链路
- **B 类（要先补前置）**：必须先有工具调用或运行记录，否则无法落地
- **C 类（不该接）**：与麦浪定位（个人/小团队 AI 工作台）冲突，或成本远大于收益

---

## 2. A 类：可直接集成（8 项）

### A1 · 运行记录（`ai_run` 观测化）✅ 已交付

- **LoopForge 对应**：Run 的节点状态、工具轨迹、产物快照（`docs/architecture.md` 的 `internal/engine`）
- **接到麦浪**：新增 `internal/modules/run`，表 `ai_agent_run`（id, conversation_id, message_id, status, node 列表 JSON, started_at, finished_at, error）
- **为什么先做**：它是"停止生成""重试""接管"的共同底座。现在麦浪的 `runs` 只是 `chat.Service` 里一个**内存 map**（`runs map[string]context.CancelFunc`），进程重启即丢，多副本不可用——这正是我清单里的 B-04
- **前置**：无
- **工作量**：中（2–3 天）
- **实际交付**：原 `ai_run` 只做跨实例取消通道，现已补 `model_name / tokens / cost_micros / error / attempt / started_at / finished_at`，新增 `GET /runs/:id` 与 `GET /conversations/:id/runs`，迁移版本 3。见 [a1-delivery.md](a1-delivery.md)。

### A2 · 运行详情页（可观测性）✅ 已交付

- **LoopForge 对应**：Live node status + tool traces + worker logs + per-node artifacts
- **接到麦浪**：`/chats/:id` 右侧加一个「运行详情」抽屉，展示本次 run 的：模型、耗时、token、重试次数、错误原文、part 明细
- **为什么划算**：数据 80% 已经在库里（`ai_message` 有 token 与 error，`ai_message_part` 有 thinking），只是没暴露
- **前置**：A1（可选，也可以先只读现有字段）
- **工作量**：小（1 天，纯前端 + 一个只读接口）
- **实际交付**：右侧「运行详情」抽屉（汇总成本/耗时/tokens + 逐条运行），失败原文直显。见 [a2-delivery.md](a2-delivery.md)。

### A3 · Script 节点（不该用 AI 的地方不用 AI）

- **LoopForge 对应**：`Script` 节点 —— 确定性 shell（build / test / lint / 出报告）
- **接到麦浪**：新增"工具型 Bot"，或 `ai_skill` 增加 `kind: script`，执行白名单命令并把输出存进 `tool_result` part
- **价值**：这是 LoopForge 最有洞察力的一条设计——**把"需要人写确定逻辑"的部分从模型手里拿走**。麦浪现在所有事都塞给模型，导致简单任务也不稳定
- **前置**：需要沙箱/白名单机制（见 C 类的边界警告）
- **工作量**：大（3–5 天，含安全边界）

### A4 · Human gate → 审核/验收 ✅ 已交付（收敛为验收记录）

- **LoopForge 对应**：Human gate 节点 + `Needs review` 收件箱；「执行完 / 测试通过 / 用户验收是三个独立事实」（`docs/bot-sop-controls.md`）
- **接到麦浪**：给 Bot 增加"发送前需确认"模式；`ai_message` 增加 `pending_approval` 状态；新增「待确认」收件箱
- **为什么值得**：麦浪现在的"发送改写"是直接执行。加门禁后，它就能承担"AI 起草 + 人审核"这种真实工作流
- **前置**：A1（要记录是谁、依据什么通过的）
- **工作量**：中（2–3 天）

### A5 · 需求（Requirement）作为一等实体

- **LoopForge 对应**：Requirement 端到端追踪，对话与 LOOP 共用
- **接到麦浪**：新增 `ai_requirement`（title, body, status, source_conversation_id），会话可挂到需求上；需求页汇总"哪些对话/消息产出了它"
- **价值**：解决"聊了一堆但不知道在交付什么"的问题；也是成本归集的天然维度
- **前置**：无
- **工作量**：中（2 天）

### A6 · 定义版本化 + 一键回滚 ✅ 已交付

- **LoopForge 对应**：`AgentDefinition.version` + `GET /revisions` + `POST /restore`（`docs/api/registry.md`）
- **接到麦浪**：`ai_bot` 现在改了就覆盖（`UPDATE`），历史无痕。加 `ai_bot_revision`（bot_id, version, payload, summary, created_at）+ 恢复接口
- **价值**：Bot 的 prompt 是最需要版本化的东西，改坏了要能退回
- **前置**：无
- **工作量**：小-中（1.5 天）
- **交付**：见 `bot-revision-delivery.md`（迁移 11 `bot_revisions`；快照含 Skill 绑定；回滚本身也可逆）

### A7 · `GET /bootstrap` 聚合首屏 ✅ 已交付

- **LoopForge 对应**：一个接口返回 projects/repositories/agents/skills/executors/… 目录摘要，token 脱敏
- **接到麦浪**：现在每次导航侧栏要打 3 个接口（`/bots`、`/contacts`、`/conversations`），首屏还要 `/session` + `/model-configs`
- **价值**：直接消掉请求瀑布；顺带解决我清单里 G-05（侧栏每次导航拉 3 个接口）
- **前置**：无
- **工作量**：小（半天）

### A8 · 成本折算成钱 ✅ 已交付

- **LoopForge 对应**：`docs/token-pricing.md` 按公开列表价算人民币，区分"会话累计"与"本轮用量"
- **接到麦浪**：`ai_model` 增加 `price_input` / `price_output`（每百万 token），会话页显示"本次 ¥0.003 / 累计 ¥1.28"
- **价值**：麦浪只显示 token 数，用户无法判断成本；加两列即可
- **前置**：无（token 已经在 `ai_message` 里）
- **工作量**：小（1 天）

---

## 3. B 类：要先补前置（5 项）

### B1 · 真正的工具调用（Tool Calling）✅ 已交付（只读工具）

- **LoopForge 对应**：角色可绑定 MCP 工具 / Skills，节点内可用
- **接到麦浪**：`gateway` 的 `ChatRequest` 加 `Tools []ToolSpec`；OpenAI 适配器发 `tools`，解析 `tool_calls` 增量；`chat.Service` 处理"tool_call → 执行 → 回灌 → 继续"循环
- **前置**：`bot.allow_tools` 目前是死字段，先让它真的生效
- **工作量**：大（4–6 天）
- **风险**：这一步做错，`part_type=tool_call` 会变成"看着有其实没执行"的假实现——宁可不上，也不要假上

### B2 · Skill 可执行 ✅ 已交付（prompt 注入 + 工具收窄，不做 script）

- **LoopForge 对应**：Skill 注册表 + SkillHub 市场 + 角色绑定 Skill
- **接到麦浪**：`ai_skill` 增加 `kind`（prompt / script / mcp）、`entry`、`schema`；`ai_bot_skill` 关联表
- **前置**：B1（没有工具调用，Skill 无处执行）
- **工作量**：中（2–3 天，在 B1 之后）

> **2026-12-23 补充**：B2 的后端能力已交付（见 `b2-skill-delivery.md`），但缺入口。
> 本轮又补上 `skill-ui-delivery.md`：Skill 的创建/编辑/删除/停用 UI、按工作空间隔离
> （迁移 10）、以及 Bot 详情页的 Skill 绑定选择器。Skill 现在是用户能自己写的东西，
> 而不是一组只能看的内置空壳。

### B3 · 条件路由（用标签，不用 DSL）

- **LoopForge 对应**：Agent 在 `submit_gate_result` 提交 `route` 标签；脚本写 `$LOOPFORGE_ROUTE_FILE`
- **接到麦浪**：只有当麦浪有了"多步 Agent"才需要。现在连单步工具调用都没有
- **前置**：B1 + B2 + 多步编排
- **工作量**：大（5 天）
- **建议**：先不做。等 B1/B2 跑通 2 周后再评估

### B4 · 自进化 / RSI

- **LoopForge 对应**：监测 → 优化 → 50% 灰度 → 发布 → 可回滚；连续 3 次无收益自动休眠
- **接到麦浪**：理论上可对 Bot 的 prompt 做 RSI
- **前置**：A6（版本化）+ A1（运行记录）+ **足量样本**
- **工作量**：很大（2–3 周）
- **诚实判断**：**现在做没有意义**。RSI 需要"同一 SOP 重复运行几十次"才有统计意义；麦浪一个 Bot 一天可能只聊 3 次，样本量根本不够，回放验证会变成噪音。等有了定时任务或团队使用后再看

### B5 · 定时任务（AI Scheduled Task）

- **LoopForge 对应**：cron agent 任务，完全权限，`timeoutMinutes` 1–240，租约，身份只由服务端决定
- **接到麦浪**：`internal/modules/schedule` + `ai_schedule_job`；复用 `chat.Service` 跑一轮
- **前置**：只要 A1（运行记录）+ 一个 cron 解析器
- **工作量**：中（3 天）
- **值得注意**：LoopForge 这条的身份安全设计必须照抄——**请求里的 `runAsUserId` 一律不认**

---

## 4. C 类：不该接（5 项，附理由）

| 功能 | 为什么不接 |
| --- | --- |
| **10 种 CLI 执行器** | 每种都要处理 home 隔离、凭据刷新、npm 安装差异。麦浪 P1 只需 OpenAI 兼容 + Anthropic 两种，十种是纯维护负担 |
| **Docker 沙箱（宿主 socket）** | LoopForge 自己在 README 写「这是给可信团队的，不是不可信多租户隔离」。麦浪若做对外服务，这条路直接排除 |
| **多仓库 checkout + PR 自动化** | 需要 GitHub App / OAuth 全套 + 分支管理。麦浪定位是"AI 工作台"，不是"代码交付平台"，接这个等于换赛道 |
| **企业 IM 三渠道（企微/飞书/钉钉）** | 每个渠道都是一套应用配置 + 回执 + 补发 + 卡片审批。若真要接，**只接一个**（建议飞书，文档最完整） |
| **子 LOOP 嵌套** | 递归编排 + 状态传播 + 取消传播，复杂度指数级。麦浪连第一层编排都没有 |

---

## 5. 推荐落地顺序（三批）

### 第一批：无前置、立刻可做（约 5–6 天）

```text
A7 bootstrap 聚合     半天   ← 立刻见效，顺手修掉侧栏 3 请求
A1 run 记录落库       2-3天  ← 底座，替代现在的内存 map
A8 成本折算           1天    ← 用户最直观的价值感
A6 Bot 版本化回滚      1.5天  ← prompt 敢改的前提
```

**交付后能说什么**：运行记录可查、成本可见、Bot 改坏能退回、首屏不再瀑布。

### 第二批：产品差异点（约 5–6 天）

```text
A2 运行详情页         1天    ← 建立在 A1 上
A4 人工门禁           2-3天  ← 建立在 A1 上
A5 需求实体           2天    ← 独立
```

**交付后能说什么**：从"聊天工具"变成"AI 起草 + 人审核 + 可追溯"的工作流。

### 第三批：能力升级（需谨慎，约 2 周）

```text
B1 真工具调用         4-6天  ← 必须先让 allow_tools 生效
B2 可执行 Skill       2-3天
B5 定时任务           3天
```

**明确不做**：B3 条件路由、B4 RSI、全部 C 类。

---

## 6. 三个必须照抄的细节（最容易漏）

- **① `onExhausted: "human"`**（`docs/api/registry.md`）：迭代/重试用尽就交给人，不是死循环、也不是静默失败。麦浪的"重新生成"应该加次数上限并在超限时明说
- **② `stale` 语义**（`docs/sop-conditional-routing.md`）：重跑后旧结果标记为过时、不进入下游输入，但**不撤销已产生的副作用**。麦浪自进化时需要同样的诚实
- **③ 身份只由服务端决定**（`docs/ai-scheduled-task-capabilities.md`）：`ownerUserId` / `runAsUserId` 一律忽略。这是最容易被写错的越权洞

---

## 7. 一句话回答

**能接的是「骨架」——运行记录、人工门禁、需求追踪、版本回滚、成本可见、聚合首屏（A 类 8 项）**；
**要等前置的是「肌肉」——工具调用、可执行 Skill、定时任务（B 类，需先补 B1）**；
**不该接的是「重装备」——十种 CLI、宿主 Docker 沙箱、多仓库 PR、三套 IM（C 类）**。

最反直觉的一条：**RSI（自进化）看着最酷，但麦浪现在的样本量根本喂不饱它**，做了只会产出噪音。它应该是"团队规模上来之后"的事，不是现在的事。
