# 麦浪 AI Workspace · 路线图

> 优化清单（**132 条唯一项**，已修 12 条）与每轮落地范围见 [optimization-backlog.md](optimization-backlog.md)。这份清单由两份各 100 条的草案合并去重而成，是唯一的 backlog。
> 本文件只保留阶段性目标，不重复条目。
>
> **当前缺口盘点**（2026-12-24，核实过代码事实）：[gap-review-2026-12-24.md](gap-review-2026-12-24.md)。

## 已完成的一轮工程加固（v0.1.1）

- Bot 改软删除 + 会话保存 Bot 名/头像快照（删除后历史仍可读）
- 模型配置真正支持切换供应商；未登记模型自动登记，不再产生空 capabilities
- 请求体 1MB / 单条消息 32000 字上限
- `max_tokens` 改由模型配置权威；Bot 只保留 temperature
- 历史按 token 预算裁剪，`streaming` 残留不再进上下文
- Bot / 会话列表批量取数，消除两处 N+1
- 前端 REST 20s 超时；主题切换后代码块重新高亮

## P0 · 已完成

- Vue 3 工程、设计令牌、侧栏/主内容布局、明暗主题
- Bot 管理（创建/编辑/删除/搜索/模型绑定/提示词/欢迎语）
- 会话管理（创建/重命名/置顶/删除/搜索/自动命名/预览）
- AI Gateway（mock / OpenAI 兼容 / Anthropic）+ 能力注册
- SSE 流式对话、停止生成、重新生成、Token 用量、Markdown + 代码高亮
- 模型配置管理、连通性测试、AES-GCM 密钥加密
- 空间与 Skills 目录、个人设置
- Skill 的创建 / 编辑 / 删除 / 停用，按工作空间隔离，绑定到 Bot
- Docker Compose（PostgreSQL + Nginx）部署
- 后端测试：Gateway 事件契约、完整流式落库、取消保留部分内容

## P1 · 多模型深化 + Agent 骨架

- Provider 故障切换与重试策略（`gateway/middleware/retry.go`）
- 用量统计与成本核算（按 workspace / bot / model 聚合）—— 当前只能按会话聚合
- Bot 配置版本管理（`ai_bot_version`），历史会话可追溯 ✅ 已交付（`ai_bot_revision` + 一键回滚）
- Agent 执行引擎：`ai_agent_run` / `ai_tool_call`，Bot 绑定 Skills
- 工具调用白名单与受限执行环境（禁止模型直接触达宿主机）
- 附件上传（MinIO/S3）与 Vision 能力路由 —— 盘点见 `gap-review-2026-12-24.md`

## P2 · 知识库与 RAG

- 文档解析、分块、向量化（`knowledge` 模块 + `ai_document_chunk`）
- 向量检索与引用回填到 message part
- 长任务异步化（worker + 队列），文档解析不阻塞请求

## P3 · 企业能力

- 多用户、RBAC、审计日志
- 团队协作与实时在线状态（WebSocket）
- 计费与额度（`billing`）
- 版本化 SQL 迁移、Prometheus + Grafana 观测

## 明确不做（当前阶段）

- 用假数据冒充 AI 能力（例如「知识库」按钮点了只弹提示却宣称已实现）
- 为架构完整性而提前引入消息队列、微服务拆分
- 把 Anthropic 协议强行塞进 OpenAI 兼容层
