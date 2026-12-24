# 更新日志

本文件记录麦浪 AI Workspace 的 notable 变更。

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

> 本项目尚未发布正式版本，以下按功能批次记录。

---

## [未发布]

### 新增

- 列表接口改为**游标分页**（`internal/platform/cursor`），成本与页码无关，
  排序键不唯一时用 `id` 做稳定 tiebreaker
- 会话列表接上游标 + 子串搜索加索引（两阶段，语义不变）
- 修时间戳混时区：SQLite 把 datetime 存成文本，库里混着 `+08:00` 与 `+00:00`
  时字符串比较不等价于时间比较（`12:00+08:00` 会被排在 `05:00Z` 之后）。
  迁移 18 统一归一化成 UTC

### 测试

- `cursor` 包补单元测试（13 个函数 / 覆盖率 95.8%）。这个包之前一个测试都没有，
  而游标错了只会在翻页时**静默**漏行或重复行
- `search` 包补 `Index.Apply` 两阶段逻辑测试（覆盖率 95.3%），
  含「粗筛 ⊇ 精筛」不变量的直接断言，并用两次变异测试验证断言有效

### 文档

- README 新增「排错」一节，按现象列出本项目实际踩过的 20 个坑
- 排错内容抽成独立文档 `mailang-docs/troubleshooting.md`（带「现象 → 章节」快速定位表），
  README 只留高频清单 + 链接

### 计划中

- 知识库 RAG 接入
- Agent 自主规划与工具编排
- 多人协作与权限细分
- 计费与用量结算

---

## [v0.1.0] - 2026-12-24

首个可运行版本。多 Bot、多模型、SSE 流式对话全链路打通。

### 新增 · 平台基线

- Go + CloudWeGo Hertz 模块化单体后端，模块划分 `identity / workspace / bot / conversation / message / model / gateway / agent / skill / knowledge`
- Vue 3 + TypeScript + Vite + Tailwind CSS 4 前端，Feature-based 组织（`features/{home,bot,chat,space,settings}`）
- 所有 AI 调用统一经过 AI Gateway，禁止任何 Bot 业务直连供应商 SDK
- 统一响应包络与错误码（`/api/v1`），SSE 事件类型固定为
  `run_started → message_start → content_delta* → usage → message_complete → done`
- 消息采用 Message + MessagePart 结构，为 thinking / tool_call / 附件 / 多模态预留
- 首次启动自动写入演示数据：1 个空间、3 个 Bot、3 个示例会话、4 个供应商、7 个模型配置
- 内置演示模型，无需任何 API Key 即可跑通完整对话链路

### 新增 · 多模态附件链路

- 附件上传、落盘、鉴权下载（Bearer token + blob URL，不把 token 放进查询串）
- 服务端图片缩放：像素超阈值时按比例缩小；无 alpha 通道时自动转 JPEG 兜底，避免照片存 PNG 反而变大
- EXIF 方向处理：8 种 orientation 全部映射到正确像素位置
- 视觉能力位校验：模型未声明 Vision 能力时直接拒绝，不做无效请求
- 附件纳入备份范围：与数据库打成同一个 tar.gz 归档，恢复后历史图片不再 404

### 新增 · 安全加固

- API Key AES-GCM 加密存储，接口只返回 `sk-a…9f2a` 形式的掩码
- 备份分块 AES-GCM 加密（分块 + 结尾标记均过认证，防截断）
- 安全响应头：`X-Frame-Options` / `X-Content-Type-Options` / `Referrer-Policy` / CSP
- 开发模式也强制鉴权（可用 `MAILANG_DEV_AUTH=off` 显式关闭）
- 生产模式启动校验：`MAILANG_SECRET_KEY`、`MAILANG_AUTH_TOKEN`、`MAILANG_ALLOWED_ORIGINS` 不满足则拒绝启动
- 仓库卫生护栏：CI 拦截数据文件、备份产物、真实密钥形态、`.env` 被跟踪

### 新增 · 数据与运维

- 版本化数据库迁移（v1 → v15），按迁移列表顺序执行
- SQLite 开启 WAL
- 接口限流：普通接口 60/分、生成接口 30/分（按 IP）
- 备份与恢复：SQLite 用 `sqlite3 .backup` 做在线一致备份，PostgreSQL 用 `pg_dump --format=custom`；恢复前自动留存 `*.pre-restore-<时间>`
- 定时备份（仅 SQLite 进程内），默认每 24 小时、保留最近 7 份
- 数据维护界面：巡检、保留期清理、局部更新、孤儿附件与孤儿 Skill 回收
- 回收站与保留期：默认 30 天，过期**永久清理不可逆**

### 新增 · 功能扩展

- Bot 版本历史与回滚
- 会话审核队列与拒绝理由
- 模型价格编辑与成本统计
- Skill 回收站与孤儿清理
- Anthropic 工具调用支持
- OpenAI 兼容协议的多模态与工具线格式

### 新增 · 可观测性

- 健康检查端点拆分语义：`/livez`（存活，不碰库）、`/readyz`（就绪，真的 ping 库，连不上返回 503）、`/healthz`（保留向后兼容）
- 容器 `HEALTHCHECK` 打 `/livez`，编排层 readinessProbe 应打 `/readyz`

### 修复

- 重新生成守卫：避免同一条用户消息被重复生成
- 取消生成跨实例可用（`POST /api/v1/runs/:id/cancel`，关闭浏览器连接不等于取消）
- SSE 增量文本与落库文本一致性校验
- 前端图片在用户与助手两个分支都显示（抽 `MessageImages` 组件共用）
- 应用内灯箱替代 `window.open`，规避浏览器弹窗拦截

### 文档

- 40+ 份交付文档（`mailang-docs/`）：API 契约、架构、数据库、设计系统、验收结论、逐项交付记录
- README 部署章节：三种部署形态、生产启动校验项、上线 checklist

### 工程

- 后端 17 个包测试全绿，`go vet` / `gofmt` 干净
- 前端 `pnpm typecheck` + `pnpm build` 干净
- CI：Go build/vet/test、Web typecheck/build、仓库卫生检查、Docker 镜像构建四个 job
- 分支保护：master 必须通过 4 个 CI check；禁止 force push / 删除分支；要求线性历史
- 容器运行时零特权：前端 nginx 以 uid 101 运行、监听 8080 非特权端口；后端以 uid 10001 运行
- 依赖更新自动化：Dependabot 每周检查 Go / pnpm / GitHub Actions，只开 PR 不自动合并
- 多架构镜像构建提速：Go 交叉编译 + 前端静态产物复用，多架构从 25 分钟降到约 1 分钟
- Issue 模板：Bug 报告 / 功能请求 / 安全漏洞 三套表单
- 依赖升级甄别：剔除两类不能自动合的 PR —— `go.mod` 的 go 指令跳大版本
  （与 Dockerfile 基镜像 `golang:1.24-alpine` 冲突）、运行时框架大版本
  （typecheck 抓不到行为变更）

[未发布]: https://github.com/zsy619/Mailang-AI-Workspace/compare/v0.1.0...HEAD
[v0.1.0]: https://github.com/zsy619/Mailang-AI-Workspace/releases/tag/v0.1.0
