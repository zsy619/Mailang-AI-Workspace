# LoopForge 功能点提取 · 清单体笔记

> 采集时间：2026-12-23 · 来源：GitHub API 实时读取（README、docs/、internal/ 目录、e2e 用例名、openapi 目录）
> 仓库：`github.com/Tencent/LoopForge`

---

## 0. 事实卡（先核实，避免凭印象）

- [x] **7,062 stars / 1,000 forks / 716 open issues**，创建于 2026-07-28，最近推送 2026-12-22
- [x] 主语言 **Go**，仓库约 **142 MB**，默认分支 `main`
- [x] 许可证：**MIT**（LICENSE 文件；GitHub API 返回 `NOASSERTION`，因其为多许可组合 + THIRD_PARTY_NOTICES）
- [x] 官网 `loopforge.cn`，Trendshift 收录
- [x] 定位一句话：**面向编码 Agent 的自托管交付工作台**——不是又一个 n8n，而是"谁做、在哪做、按什么顺序、谁验收"
- [x] topics 里最能说明定位的：`human-on-the-loop`、`agent-orchestration`、`sdlc`、`sop`、`workflow-engine`、`self-hosted`

---

## 1. 两个入口（产品的骨架）

- [x] **Chat with Main Bot**：对话即开工——自动开 Docker 沙箱、拉仓库、派给项目角色、最后开 PR
- [x] **Run a LOOP**：可复用的交付流水线，引擎按节点顺序跑，节点自带沙箱
- [x] 两条路**共用同一套"需求"实体**，所以对话里改的和 LOOP 跑的都计入交付与成本报表
- [x] 对话可以**反向控制 LOOP**：启动 / 暂停 / 恢复 / 接管正在跑的 run

---

## 2. LOOP（SOP）引擎

- [x] **五种节点**：Agent（角色）/ Script（确定性 shell）/ Human gate（人工门禁）/ Sub-LOOP（子流程）/ Preview build（静态站构建归档）
- [x] 节点**声明产物与依赖**，引擎在依赖完成后才启动该步（DAG 调度）
- [x] **分支并发**：`internal/engine` 中「就绪分支同时在同一 run workspace 执行」；取消后单支重跑会恢复被取消的兄弟分支
- [x] **条件路由**（`docs/sop-conditional-routing.md`）：
  - [x] 标签路由：Agent 在 `submit_gate_result` 里提交 `route`（字符串或数组），可用标签会写进它的 prompt
  - [x] 脚本路由：脚本写 JSON 到 `$LOOPFORGE_ROUTE_FILE`
  - [x] 产物路由：声明 JSON 产物 + JSON Pointer（如 `/size`）+ 标量比较
  - [x] `default` 边只在其它条件都不匹配时选中；全不匹配且无 default → 该节点失败并回显可用标签
  - [x] 未选中分支标记 **skipped** 不执行
- [x] **汇合规则两档**：`all_success`（有 skip 就 skip）/ `none_failed_min_one_success`；设计器会对"条件汇合仍用默认规则"给警告
- [x] **失败回退边（rework edges）**：检查失败可把工作打回上游节点
- [x] **重跑语义处理得很细**：重跑或打回会重新求值条件；旧分支结果标记 **stale** 且不进入下游产物输入；但**不撤销**旧分支已写入共享工作区的文件
- [x] **角色指纹校验**：产物路由的 Agent 节点在 run 开始时记录角色配置；重试时若所选角色配置已变，要求恢复或开新 run，避免"用新角色重放旧结果"
- [x] `route.decided` 写入 telemetry，路由决策可追溯
- [x] 内置模板：backend / frontend / bug-fix / product；内置 LOOP 是**只读蓝图**，需复制到项目才能改
- [x] 版本历史与发布（publish）

---

## 3. 角色（Role）= 可复用的执行单元

- [x] 一个角色打包：prompt + executor + model + rules + Skills + MCP 工具 + 产物声明 + 门禁
- [x] 同一角色既能当 **LOOP 节点**，也能当**对话里的 subagent**（一份定义两处复用）
- [x] 规划 / 实现 / 评审 / 测试各自独立角色、独立模型——避免"自己评审自己"
- [x] 角色的知识库开关、执行器、模型都可单独指定

---

## 4. 执行器（10 种 CLI）

- [x] CodeBuddy、Codex、Claude Code、OpenCode、Cursor CLI、Antigravity、Kimi Code、Pi、DeepSeek Harness、ZCode
- [x] **凭据三种模式**：个人 Key / 管理员配置的共享 Key（仅聊天与 LOOP，且限定模型白名单）/ 已连接执行机的本地登录
- [x] 按场景选执行器：聊天、需求澄清、Bot 回复、通知报告、run 评估、静态预览，**每处独立**
- [x] 每个 LOOP 角色可选自己的 CLI；内置模板继承"负责人"的执行器
- [x] 后 7 种 CLI 每次运行使用**私有 home 目录**保存模型与 MCP 配置（隔离）
- [x] Antigravity 可复用执行机所有者的账号登录，Runner 会把刷新后的凭据写回原存储
- [x] 首次使用从 npm 安装并缓存（OpenCode/Kimi/Pi/Claude Code）

---

## 5. 执行环境（三层）

- [x] **平台 worker**（`cmd/agentflow` API/worker/combined）
- [x] **Docker 沙箱**（默认 compose 通过宿主 docker socket 启容器）
- [x] **连接的本地执行机 / Runner**（`cmd/agentflow-runner`，个人机与池化机；e2e 有 `35-runner-mode`、`36-cloud-pool`）
- [x] 仓库缓存（`docs/conversation-workspaces.md`「仓库缓存」）
- [x] 沙箱镜像复用已安装的 runtime 镜像，自定义 Dockerfile 才构建新镜像

---

## 6. 对话工作台

- [x] 每次会话独立设置：**执行器 / 模型 / 权限模式**
- [x] `@` 引用：角色、Skill、需求、LOOP、仓库
- [x] 回复过程中**消息排队**，`Steer` 可打断并立即发送
- [x] 生成的文件在**侧栏**打开：预览 / 源码 / 下载
- [x] 会话即工作区：按需起 Docker 沙箱、检出项目仓库、项目角色作为原生 subagent
- [x] 会话与协作的 **Token 统计**

---

## 7. 需求 → 交付

- [x] 需求端到端追踪，无论来自 LOOP 还是对话
- [x] PR/MR 状态跟踪、**合并检测**、`mode=direct` 直接合入共享分支
- [x] 仓库身份 `github:owner/repo`（兼容字段 `gongfengProjectId`）
- [x] GitHub OAuth App 设备码流程（无需 PAT；手动 PAT 也保留）
- [x] 非 GitHub（GitLab/Gitea/Gogs）走 Git SSH + 平台 API token 或 MCP
- [x] Issue 派发（`issues_dispatch`）、需求操作历史

---

## 8. 运行与审批（产品最硬的差异点）

- [x] 节点实时状态、**工具调用轨迹**、worker 日志
- [x] **每节点产物快照** + 工作区预览
- [x] 统一 **Needs review** 收件箱：所有等你的门禁在一个地方
- [x] 门禁三选一：通过继续 / 补上下文重跑该步 / 打回上游
- [x] 暂停、恢复、接管（take over）
- [x] 失败重试、从任意节点重跑
- [x] 把"节点执行完""测试通过""用户验收"当**三个独立事实**（`docs/bot-sop-controls.md` 明确写死不混用）
- [x] 验收凭据落库 `workflowSnapshot.groupCompletion`（发起人/依据/来源会话/时间）
- [x] 明确：**验收不会把没跑的测试改成通过，也不代表已合并**

---

## 9. 知识库连接器（6 类）

- [x] 四大原生只读 REST：**Obsidian**（Local REST API）、**Notion**（Block→Markdown）、**思源 SiYuan**（:6806）、**飞书**（Wiki + 云文档，tenant_access_token 自动续期）
- [x] **WeKnora** 连接器（`/api/v1`，`X-API-Key`）
- [x] **通用 MCP** 连接器（Streamable HTTP；`none`/`bearer`/`headers`/`oauth`）
- [x] 统一暴露 4 个只读工具：`list_knowledge_bases` / `search_knowledge` / `list_documents` / `read_document`
- [x] **凭据零下发**：`secret_ciphertext` + AES-GCM；OAuth 2.0（PKCE / DCR / State Cookie 防 CSRF / 自动刷新）
- [x] 短期只读代理令牌 `afkb1.` 签发给节点，节点拿不到原始凭据
- [x] 统一 SSRF 防护拨号器
- [x] 引用回填：回答里 `[1][2]` 角标 + 可展开「参考来源」；`MarkKnowledgeReadCited` + `citedCount` 落库
- [x] 用量统计：连接器调用、文档命中、被引用次数、近期明细

---

## 10. RSI 工作台（自进化，最有想象力的一块）

- [x] 核心理念：以 **SOP 为维度**自动追踪每次运行的成本/效率/质量，沉淀 prompt 与规则改进稿
- [x] **三阶段闭环**：`监测中 → 优化中 → 灰度中`（失败回监测并给原因 + 重试）
- [x] 优化优先级 `P1 > P2 > P3 > P4`，四个维度：省 Token / 省工具 / 提速度 / 一次成功；内置预设「省成本 / 提速度 / 求稳定」
- [x] 拖拽或 ↑↓ 调序，第一项标 `P1 主目标`
- [x] 每轮汇总次数 1–100（默认 10），达到阈值的**新增终态运行**触发优化判断
- [x] **隔离历史回放验证**：用历史样本重放，全部通过才允许灰度（`docs/rsi-workbench.md` 安全边界一节）
- [x] **50% 灰度**对照新旧版本，按真实业务指标判定 `发布 v(N+1)` 或 `停止灰度`
- [x] **一键回滚到任意 `vN`**
- [x] **连续 3 次无收益自动休眠**，可手动唤醒
- [x] 默认**每个 SOP 关闭自动进化**（防止升级后误烧 Token）
- [x] 对话修改、手动编辑、版本回滚产生的变更也纳入同一版本趋势与 Diff
- [x] 5 大指标卡：SOP 评分（0–100，RunEval 均分或 65% 稳定性 + 35% 效率）、平均 Token、平均工具调用、耗时、一次成功率

---

## 11. AI 定时任务

- [x] cron 型 agent 任务，拥有与主页对话一致的**完全权限**（平台读写、LOOP、工作区、浏览器、MCP、Skill）
- [x] 每轮时限 `timeoutMinutes` 1–240（默认 30），关页面继续跑，超时停 CLI + 停本轮 MCP 调用
- [x] 执行身份**只由服务端决定**（最后保存人）；请求里的 `ownerUserId` / `runAsUserId` 不生效
- [x] 执行期维护**租约**，结束保存并释放；工作区绑定可持久化
- [x] 支持 `runs_start` / `runs_retry` / `runs_wait`（单次最多等 25s，返回 `timedOut` 可续等）
- [x] 后台自动任务**默认不使用平台共享 Key**（避免无人值守烧配额）
- [x] 触发配置：按需求状态扫描 + 基线门禁后自动派发 LOOP

---

## 12. 企业 IM 渠道

- [x] **企业微信**：群机器人 Webhook，通知时可 @ 成员
- [x] **飞书**：自建应用、用户绑定、送达与重试、入站确认与故障恢复
- [x] **钉钉**：企业内部应用、私聊闭环验收清单
- [x] **通知卡片直接审批**（在飞书/钉钉里点，不用回网页）
- [x] 主动通知、过期回复补发、网页确认三件套
- [x] 从聊天发起的 run，进展回到发起的会话
- [x] Bot 直接采用自然语言回答（不再套模板）

---

## 13. 可观测性与成本

- [x] Token 成本按**人民币**统计，覆盖 LOOP 与对话，按公开列表价
- [x] 区分"会话累计"与"本轮用量"（CodeBuddy 的坑单独写了小节）
- [x] 价格版本与适用范围、官方价格来源可查（`docs/token-pricing.md`）
- [x] 工程指标 + 业务域报表，可导出**静态 HTML/SVG**
- [x] `internal/observability`、`procwatch`、telemetry 事件（如 `route.decided`）
- [x] 通知系统（`internal/notification`）

---

## 14. 平台与协作

- [x] 账号密码登录，**第一个注册者成为管理员**
- [x] 项目与成员、角色权限（Owner / 管理员 / 非 viewer 成员 / viewer）
- [x] **加入申请**流程（e2e `59-project-join-requests`）
- [x] 明/暗/跟随系统主题
- [x] 管理页**中英双语**；聊天工作台目前只有中文（README 明说）
- [x] **OpenAPI 描述的 HTTP + MCP API**：`cmd/agentflow-mcp`（公共 MCP）、`cmd/agentflow-gate-mcp`（结构化门禁结果）
- [x] Skill 注册表 + **SkillHub 市场**（e2e/ui `04-skillhub-market`）
- [x] 共享定时任务（`docs/api/shared-schedules.md`）

---

## 15. 工程与交付

- [x] Go 单体多进程：`agentflow`（API/worker）、`agentflow-runner`、两个 MCP、`loopforge-account`
- [x] **MySQL** + 显式迁移（`migrations/`，编号到 049+）
- [x] `internal/repo` 一个业务域一个仓储；`internal/httpapi` 一个业务域一个 handler
- [x] `compose.yaml` + `start.sh` 安装器：检查 Docker/Compose/Python3/curl，缺啥装啥
- [x] GHCR 固定镜像 digest；南京大学镜像仅在 **digest 一致**时才用，否则回退官方
- [x] 嵌入式前端（`web` 目录编进二进制）
- [x] e2e 规格：25 个 API 用例（含 `90-route-sweep`、`95-route-probes` 路由巡检）+ 7 个 Playwright UI 用例
- [x] `.gitleaks.toml`、SECURITY.md、CODE_OF_CONDUCT、CONTRIBUTING（中英）
- [x] OpenAPI 有测试（`openapi_test.go`），契约会随 CI 校验

---

## 16. API 契约的三个可复用模式（`docs/api/registry.md`）

- [x] **① 一个 `GET /api/bootstrap` 聚合首屏**：一次返回 projects / repositories / agents / rules / skills / mcpServers / executors / sandboxes / workflows / scheduleJobs / storage
  - [x] 敏感 token 在聚合接口里**脱敏**
  - [x] Agent 只返回「目录摘要」，省略 prompt / verification 等大字段；要全量就单独调详情
  - [x] 直接消掉首屏 8 个请求的瀑布
- [x] **② 定义即版本化实体**：`AgentDefinition` 带 `version`，另有独立 revision 表
  - [x] `GET /agents/{id}/revisions` 列历史
  - [x] `GET /agents/{id}/revisions/{revisionId}` 取某一版
  - [x] `POST /agents/{id}/revisions/{revisionId}/restore` **一键回旧版**
  - [x] revision 不属于该实体时返 404（防跨实体越权读）
- [x] **③ 角色自带循环策略**：
  ```json
  "loop": { "enabled": true, "maxIterations": 3, "exitCondition": "all_gates_pass", "onExhausted": "human" }
  ```
  - [x] 关键在 `onExhausted: "human"`——迭代用尽就交给人，不是死循环也不是静默失败
- [x] **列表不分页、`PUT` 按 id 覆盖**（官方明说）：简单，但换来数据量上限，迁移前要评估

---

## 17. 值得直接借鉴的 12 个设计

> 面向你自己的两个项目：**麦浪 AI Workspace**（Go + Vue 多 Bot 工作台）与 **x运营插件**（Chrome 侧栏）。

- [ ] **① 三种节点分离**：Agent（要 AI）/ Script（不要 AI 的地方坚决不用 AI）/ Human gate（该人决定就停）。麦浪现在只有"聊天"，缺 Script 与 gate，这就是它像玩具的原因
- [ ] **② 门禁是产品骨架**，不是弹窗：把"执行完""测试通过""用户验收"当三个独立事实，验收凭据落库。可直接照搬到麦浪的"发布/发送"前
- [ ] **③ 角色 = prompt + 模型 + 规则 + Skills + 工具 + 产物声明**，一份定义同时用于节点和对话 subagent
- [ ] **④ 条件路由用"标签"而不是表达式**：Agent 提交 `route`，可用标签写进 prompt；脚本写 JSON 文件。麦浪若做 Agent，这比 DSL 便宜得多
- [ ] **⑤ 重跑的脏数据语义**：旧分支标 `stale`、不进下游输入，但**不撤销已写文件**；角色配置变了就拒绝重放。这条最容易漏
- [ ] **⑥ 汇合规则必须显式**：默认 `all_success` 遇上条件分支会误 skip，设计器要主动警告
- [ ] **⑦ 连接器统一 4 个只读工具** + 短期代理令牌（`afkb1.`），业务侧永远拿不到原始凭据；回答用 `[N]` 角标回填证据
- [ ] **⑧ RSI 三阶段闭环**：先"隔离历史回放"再"50% 灰度"，绝不直接改线上 prompt；连续无收益自动休眠
- [ ] **⑨ 定时任务的身份只由服务端决定**，请求里的 `runAsUserId` 一律不认——这是最容易出的越权洞
- [ ] **⑩ 成本按公开列表价算成钱**（不只是 token 数），区分"累计"与"本轮"
- [ ] **⑪ 安装器带 digest 校验的镜像加速**：换镜像必须 digest 一致才用，否则回退官方
- [ ] **⑫ 路由巡检测试**（`90-route-sweep` / `95-route-probes`）：把"所有端点都还能打通"做成 CI，而不是等用户报 404

### 对 x运营插件 最直接的三条

- [ ] **审批卡片进 IM**：飞书/钉钉里直接点"通过"，避免回网页——插件现在是"人必须在侧栏前"
- [ ] **口吻/风格预设做成"模板市场"**：LoopForge 的共享任务模板 = 你的风格预设，应可导入导出、版本化
- [ ] **每轮成本可见**：现在只显示 token 数，可加"按列表价折算"，让人知道一次改写花多少钱

---

## 18. 明确不适用 / 不建议照搬

- [ ] **Docker socket 挂载**：官方自己写「这是给可信团队的，不是不可信多租户隔离」。麦浪若做 SaaS，这条路直接排除
- [ ] **默认监听 0.0.0.0 + 全实例可读**：它自己标为"可信团队"模型；麦浪要在 README 里明确写死边界，别让人误部署到公网
- [ ] **MySQL + 49 个迁移**：麦浪现在 SQLite/Postgres 双支持更轻；不必为了对齐而上 MySQL
- [ ] **十种 CLI 适配**：维护成本极高（每个 CLI 的 home 隔离、凭据、npm 安装都不同）。麦浪 P1 只需 OpenAI 兼容 + Anthropic 两种
- [ ] **Local 版（`loopforge-cli`）已废弃**：别照着它做架构，只可参考其 artifacts 目录约定
- [ ] **716 个 open issues**：说明"编排 + 沙箱 + 审批"组合的复杂度是真实成本，不要低估

---

## 19. 待你自己验证的点（我无法从文档确证）

- [ ] 716 个 open issue 里有多少是阻塞级别的（我只看了计数，没逐条读）
- [ ] `docs/validation.md` 的「Boundaries」章节列了哪些未覆盖范围（该文件 28 KB，我只读了纲目）
- [ ] `openapi.yaml` 的确切端点数（文件超 1 MB，contents API 不返回内容；需 `git clone` 后本地统计。已确认它被 `openapi_test.go` 在 CI 里校验）
- [ ] RSI 的"隔离历史回放"具体怎么保证不与线上数据串味（文档给了原则，实现细节未逐行读）
- [ ] SkillHub 市场是内置目录还是可对接外部注册表（e2e 有 UI 用例，语义未确证）

---

## 20. 一句话结论

- [x] LoopForge 真正的护城河不是"能调 Agent"，而是 **① 把交付过程变成有门禁、有产物、可重跑的图** + **② 让这张图自己进化（RSI）** + **③ 多执行器与多运行时的可插拔**。
- [x] 对麦浪最该抄的是 **①②**（图 + 门禁 + 重跑语义），对 x运营插件最该抄的是 **门禁卡片 + 模板市场 + 成本可见**。
- [x] 最不该抄的是 **十种 CLI 与 Docker socket 边界**——那是它的规模与定位决定的，不是通用最优解。
