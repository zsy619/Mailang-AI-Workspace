# 麦浪 AI Workspace

> 多 Bot · 多模型 · 多 Agent 的 AI 工作平台
> Mailang · One Workspace. Multiple AI Agents.

麦浪（Mailang）是一个可自托管的 AI 工作台：创建多个 Bot，为每个 Bot 绑定不同的模型与角色设定，在一个界面里完成对话、会话管理与模型配置。后端是模块化单体的 Go 服务，所有模型调用统一经过 AI Gateway，前端是 Vue 3 + Tailwind 的 Modern Native 界面。

界面与交互严格遵循 `mailang-docs/design-system.md`：248px 可折叠侧栏、64px Header、820px 消息列宽、`#F8F8FA` 侧栏底、柔和紫强调色，全部颜色通过 CSS Variables 管理。

---

## 快速开始

环境要求：**Go 1.22+**、**Node.js 20+**、**pnpm**。本地开发默认使用 SQLite，**无需数据库或 API Key 即可跑通完整链路**（内置演示模型）。

```bash
# 1. 安装依赖
make install

# 2. 一键启动前后端（等待健康检查通过，Ctrl+C 一起停）
make dev
```

打开终端输出的地址即可（默认 http://localhost:5173；若该端口被其他项目占用会自动顺延到 5174+，界面地址以输出为准）。

也可以分开启动：

```bash
make dev-server   # 终端 A → http://localhost:8787
make dev-web      # 终端 B → http://localhost:5173
```

首次启动会自动写入演示数据：1 个空间、3 个 Bot、3 个示例会话、4 个供应商、7 个模型配置。默认使用内置演示模型，无需任何 API Key 即可跑通对话。

### 接入真实模型

进入 **设置 → 模型 → 新增模型配置**：

| 供应商 | 选择 | 模型 code | Base URL |
| --- | --- | --- | --- |
| DeepSeek | DeepSeek | `deepseek-chat` | `https://api.deepseek.com/v1` |
| OpenAI | OpenAI 兼容 | `gpt-4o-mini` | `https://api.openai.com/v1` |
| Anthropic | Anthropic | `claude-sonnet-4-5` | `https://api.anthropic.com` |
| Ollama / vLLM | OpenAI 兼容 | 你的模型名 | 你的地址 |

填入 API Key 后点击「测试连接」，再在 Bot 详情页把模型切换过去即可。API Key 使用 **AES-GCM 加密存储**，接口只返回 `sk-a…9f2a` 形式的掩码。

### 备份与恢复

服务内置**定时备份**（SQLite）：默认每 24 小时一次，启动时若最新备份已过期会立刻补一次。

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `MAILANG_BACKUP_INTERVAL_HOURS` | `24` | 间隔；`0` 关闭定时备份 |
| `MAILANG_BACKUP_DIR` | `../backups` | 输出目录 |
| `MAILANG_BACKUP_KEEP` | `7` | 保留份数 |

也可以手动运行脚本（PostgreSQL 必须用这种方式）：

```bash
make backup                                   # 备份到 backups/（自动校验完整性 + 写 sha256）
make backups                                  # 查看已有备份
make restore FILE=backups/mailang-xxx.db      # 恢复（需先停止服务）
```

- SQLite 开了 WAL，脚本用 `sqlite3 .backup` 做**在线一致备份**，不是直接 `cp`
- PostgreSQL 用 `pg_dump --format=custom`
- 覆盖前会把当前库另存为 `*.pre-restore-<时间>`，恢复错了能退回去
- 默认只保留最近 7 份（`BACKUP_KEEP` 可调）

> 为什么必须有备份：回收站超过保留期会被**永久清理**（`MAILANG_TRASH_RETENTION_DAYS`，默认 30 天），清理不可逆。

### Docker 一键部署

```bash
# 生产模式会校验安全配置，密钥/token 必须显式提供（未提供则拒绝启动）
export MAILANG_SECRET_KEY=$(openssl rand -hex 24)
export MAILANG_AUTH_TOKEN=$(openssl rand -hex 24)
export MAILANG_ALLOWED_ORIGINS=http://localhost:8080   # 你的实际访问域名

make up          # PostgreSQL + 后端 + Nginx 前端 → http://localhost:8080
make logs
make down
```

开启鉴权后，前端需要携带 token：在浏览器控制台执行 `localStorage.setItem('mailang_token', '<你的 MAILANG_AUTH_TOKEN>')`，或由网关统一注入请求头。

---

## 已实现的功能（P0）

| 模块 | 能力 |
| --- | --- |
| 首页 | 问候语、Bot/会话/模型统计、最近会话、我的 Bot |
| Bot 管理 | 创建、编辑、删除、搜索；名称/头像/简介/标签；模型绑定；Temperature、max tokens；System Prompt；欢迎语；工具开关（P1 预留） |
| 对话 | SSE 逐字输出、停止生成、重新生成、Markdown 渲染、代码高亮 + 一键复制、思考过程折叠、Token 用量、临时切换模型、会话重命名/置顶/删除、自动命名 |
| 会话 | 按 `bot_id` 过滤、关键词搜索、游标分页加载更早消息 |
| 模型 | 供应商与模型注册、workspace 级配置、连通性测试、默认模型、启用/禁用、密钥加密 |
| 空间 | 工作空间列表与详情、Skills 目录、知识库占位（P2） |
| 设置 | 个人资料（昵称/头像）、明暗主题（浅色/深色/跟随系统） |
| 全局 | 侧栏折叠、主题持久化、统一响应包络与错误码、Toast、空态、骨架屏、响应式 |

**未实现、且不伪造**：知识库 RAG、Agent 自主规划、多人协作、计费。这些在 `mailang-docs/roadmap.md` 中列出了交付阶段与预留接口。

---

## 项目结构

```text
.
├── mailang-web/                 # Vue 3 + Vite + TS + Tailwind CSS 4
│   └── src/
│       ├── app/router.ts
│       ├── layouts/WorkspaceLayout.vue
│       ├── components/{ui,common,layout}/
│       ├── features/{home,bot,chat,space,settings}/   # Feature-based：api + views + components
│       ├── lib/{http,sse,markdown,types,utils,toast}.ts
│       ├── stores/{app,session}.ts
│       └── styles/index.css     # 设计令牌（CSS Variables + Tailwind @theme inline）
├── mailang-server/             # Go + Hertz + Gorm
│   ├── cmd/api/main.go
│   └── internal/
│       ├── modules/{identity,workspace,bot,conversation,models,gateway,chat,skill}/
│       ├── platform/{database,security}/
│       ├── router/router.go
│       └── app/app.go           # 组装根：config → db → gateway → router
├── mailang-docs/
│   ├── api-contract.md          # 前后端唯一事实来源
│   ├── design-system.md
│   ├── architecture.md
│   ├── database.md
│   └── roadmap.md
├── deployments/                 # Dockerfile.server / Dockerfile.web / nginx.conf / compose
├── AGENTS.md                    # AI 编程规范
└── Makefile
```

---

## 常用命令

```bash
make dev-server    # Go 后端 (:8787)
make dev-web       # 前端 (:5173)
make test          # 后端测试（含 SSE 全链路与取消）
make lint          # go vet + vue-tsc
make build         # 构建前后端
make up / down     # Docker Compose
make reset-db      # 删除本地 SQLite，重启后重建演示数据
```

---

## 架构要点

1. **所有 AI 调用经过 Gateway**：`bot`/`conversation` 模块不 import 任何供应商 SDK；`gateway` 只暴露 `Provider` 接口与 `StreamEvent`。
2. **模块单向依赖**：`chat`（编排）→ `conversation`/`bot`/`models`/`workspace`；`bot` 通过 `Counter` 接口反向拿会话数，避免循环依赖。
3. **消息是 Message + MessagePart**：没有 `content` 字段，为 thinking / tool_call / 附件 / 多模态预留。
4. **取消生成是独立接口**：`POST /api/v1/runs/:id/cancel`，关闭浏览器连接不被当作取消；取消后保留已生成内容并标记 `cancelled`。
5. **SSE 事件固定**：`run_started → message_start → content_delta* → usage → message_complete → done`，失败时插入 `error`。
6. **密钥加密**：AES-GCM（key = SHA-256(MAILANG_SECRET_KEY)），密文入库，DTO 只出掩码。

详见 [architecture.md](mailang-docs/architecture.md) 与 [database.md](mailang-docs/database.md)。

---

## 配置

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `MAILANG_HTTP_ADDR` | `:8787` | 监听地址 |
| `MAILANG_DB_DRIVER` | `sqlite` | `sqlite` 或 `postgres` |
| `MAILANG_DB_DSN` | `./data/mailang.db` | SQLite 路径或 PG 连接串 |
| `MAILANG_SECRET_KEY` | dev 占位值 | **生产必须替换**（≥16 字符），用于加密 API Key；沿用默认值会拒绝启动 |
| `MAILANG_AUTH_TOKEN` | 空 | 设置后所有 `/api/v1/*` 需要 `Authorization: Bearer <token>`；生产必须设置 |
| `MAILANG_ALLOWED_ORIGINS` | 空 | 逗号分隔的 CORS 白名单；留空仅开发可用（允许跨域但不发送凭据），生产禁止 `*` |
| `VITE_API_BASE` | `/api/v1` | 前端请求前缀（开发态由 Vite proxy 转发） |

---

## P0 验收

打开平台 → 新建 Bot → Bot 出现在列表与侧栏 → 点击 Bot 建会话 → 发消息 → SSE 流式返回 → 消息入库 → 刷新后会话与历史完整恢复 → 可停止生成、可重新生成、可切换模型。

以上路径已通过后端集成测试（`mailang-server/internal/modules/chat/service_test.go`）与浏览器实测覆盖。

逐项结论、证据与已知限制（真实供应商账户欠费等）见 [acceptance.md](mailang-docs/acceptance.md)。
