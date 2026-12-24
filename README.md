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

完整的部署步骤（Docker Compose / 裸机）见下方 [部署](#部署) 章节。

---

## 部署

三种部署形态，按你的环境挑一种。

### 形态一 · Docker Compose（推荐用于生产）

前置：Docker 24+、Docker Compose v2。

```bash
git clone https://github.com/zsy619/Mailang-AI-Workspace.git
cd Mailang-AI-Workspace

# 1. 生成生产密钥（下面三个值务必自己生成，别用示例值）
export MAILANG_SECRET_KEY=$(openssl rand -hex 24)     # 加密 API Key 用
export MAILANG_AUTH_TOKEN=$(openssl rand -hex 24)     # 接口鉴权用
export MAILANG_ALLOWED_ORIGINS=https://你的域名        # CORS 白名单，不能含 *

# 2. 起服务（PostgreSQL + 后端 + Nginx 前端）
make up

# 3. 看日志 / 停止
make logs
make down
```

启动后访问 **http://localhost:8080**。

| 服务 | 端口 | 说明 |
| --- | --- | --- |
| Nginx（前端 + API 反代） | `8080` | 唯一对外入口，SSE 走这里。容器内监听 8080（非特权端口），以非 root 用户运行 |
| 后端 Go 服务 | `8787` | 仅容器网络内可达，不对外暴露 |
| PostgreSQL | `5432` | 仅容器网络内可达 |

**生产模式会拒绝启动**，如果以下任一不满足：

| 校验项 | 要求 |
| --- | --- |
| `MAILANG_SECRET_KEY` | ≥16 字符，且不能是 `.env.example` 里的开发占位值 |
| `MAILANG_AUTH_TOKEN` | ≥16 字符（为空等于所有接口完全开放） |
| `MAILANG_ALLOWED_ORIGINS` | 逗号分隔的具体来源，不能含 `*` |

> [!IMPORTANT] 鉴权开启后前端必须带 token
> 在浏览器控制台执行一次：`localStorage.setItem('mailang_token', '<你的 MAILANG_AUTH_TOKEN>')`
> 或由你的网关统一注入 `Authorization: Bearer <token>` 请求头。

### 形态二 · Docker Compose 换 SQLite

不想装 PostgreSQL 时，编辑 `deployments/docker-compose.yml`，把 `mailang-server` 的环境变量改为：

```yaml
      MAILANG_DB_DRIVER: sqlite
      MAILANG_DB_DSN: '/app/data/mailang.db'
```

并给该服务挂一个持久化卷（否则容器重建后数据全丢）：

```yaml
    volumes:
      - mailang-data:/app/data
```

同时在文件末尾的 `volumes:` 段落里加上：

```yaml
volumes:
  pgdata:
  mailang-data:
```

> SQLite 模式下**进程内定时备份可用**；PostgreSQL 模式必须靠 `scripts/backup.sh` + 宿主定时任务。

### 附件存储位置

附件（图片）**不在数据库里**，是磁盘上的文件。默认位置由 `MAILANG_UPLOAD_DIR` 决定。
compose 里已经挂好了持久化卷：

| 服务 | 容器路径 | 卷 |
| --- | --- | --- |
| `mailang-server` | `/app/data/uploads` | `attachments` |
| `postgres` | `/var/lib/postgresql/data` | `pgdata` |

所以 PostgreSQL 模式下，**附件和数据库是两个独立的卷** —— 备份时会被打成同一个 tar.gz 一起带走，但平时各自独立存在。

> [!WARNING] 换了 compose 配置记得重建卷
> 加卷之后旧容器里的数据不会自动迁移。需要的话先备份再重建：
> `docker compose -f deployments/docker-compose.yml down` → `make up`。

### 用发布镜像而不是本地构建

每个版本都会往 GitHub Container Registry 推两个镜像（多架构，amd64 + arm64）：

```bash
docker pull ghcr.io/zsy619/mailang-ai-workspace-server:0.1.0
docker pull ghcr.io/zsy619/mailang-ai-workspace-web:0.1.0
```

> [!NOTE] 镜像路径必须全小写
> 仓库名 `Mailang-AI-Workspace` 含大写，但 GHCR 只接受小写路径，
> 所以镜像名是 `mailang-ai-workspace-server` / `-web`。
> 要用官方镜像，把 compose 里的 `build:` 换成 `image:` 即可。

### 多架构镜像怎么构建的

两个镜像都支持 `linux/amd64` 与 `linux/arm64`（同一个 tag 拉下来自动选对架构）。

构建方式做过一次调整：最初让 buildx 在**每个架构上各跑一遍**完整构建，
arm64 走 QEMU 模拟执行 `pnpm install` + `vite build`，单次要 25 分钟以上，
而且构建缓存基本不命中。

现在的做法：

| 镜像 | 做法 |
|---|---|
| 后端 | Go 交叉编译（`GOARCH=$TARGETARCH`），编译器跑在宿主架构上 |
| 前端 | builder 阶段钉在 `$BUILDPLATFORM`，产物是架构无关的静态文件 |

QEMU 于是只用来跑最终的镜像层（几乎不耗 CPU）。实测本地多架构构建：
后端 36 秒、前端 59 秒。

### 形态三 · 裸机运行（开发 / 内网）

前置：**Go 1.23+**、**Node.js 20+**、**pnpm**。

```bash
make install     # go mod download + pnpm install
make dev-server  # 终端 A → http://localhost:8787
make dev-web     # 终端 B → http://localhost:5173
```

或一键起（等待健康检查通过，Ctrl+C 一起停）：

```bash
make dev
```

本地开发默认用 SQLite，**无需数据库、也无需任何 API Key 就能跑通完整对话链路**（内置演示模型）。首次启动自动写入演示数据：1 个空间、3 个 Bot、3 个示例会话、4 个供应商、7 个模型配置。

前端端口若被占用会自动顺延到 5174+，以终端输出为准。

### 生产环境 checklist

上线前逐项确认：

- [ ] `MAILANG_SECRET_KEY` 已替换为随机值（不是 `.env.example` 里的占位值）
- [ ] `MAILANG_AUTH_TOKEN` 已设置，且前端能带上它
- [ ] `MAILANG_ALLOWED_ORIGINS` 是你的真实域名，没有 `*`
- [ ] `MAILANG_BACKUP_PASSPHRASE` 已设置（备份里是**全部对话明文**）
- [ ] 数据库有持久化卷，重启不丢数据
- [ ] 定时备份已跑通并验证过能恢复
- [ ] TLS 在上游（网关 / 反代 / Ingress）终结，HSTS 头才能开启

> [!CAUTION] 备份是明文的
> 备份文件里包含**全部对话内容**（API Key 倒是 AES-GCM 密文）。
> `MAILANG_BACKUP_PASSPHRASE` 配了之后备份才会加密。
> 口令丢了备份就恢复不了——**口令必须和备份分开保管**。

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
make dev           # 一键起前后端（Ctrl+C 一起停）
make test          # 后端测试（含 SSE 全链路与取消）
make lint          # go vet + vue-tsc
make build         # 构建前后端
make up / down     # Docker Compose
make backup        # 备份数据库到 backups/
make restore FILE=backups/mailang-xxx.db   # 恢复（需先停服务）
make reset-db      # 删除本地 SQLite，重启后重建演示数据
```

---

## CI

`.github/workflows/ci.yml` 在每次 push 与 PR 时跑四件事：

| Job | 内容 |
| --- | --- |
| `server` | `go build` + `go vet` + `go test ./...` |
| `web` | `pnpm typecheck` + `pnpm build` |
| `hygiene` | 检查数据/备份文件、真实密钥、`.env` 没被跟踪 |
| `docker` | 构建前后端镜像，验证 Dockerfile 没坏 |

`hygiene` 这一项是给公开仓库加的护栏：仓库里一旦混进 `.db`、`.tar.gz`、`sk-…` 形式的真实 API Key 或 `.env`，CI 会直接失败。

### 其他工作流

| 工作流 | 触发 | 作用 |
| --- | --- | --- |
| `release.yml` | 打 `v*` tag | 校验 → 构建多架构镜像推 GHCR → 生成 Release |

> [!NOTE] 为什么没有「Dependabot 自动 approve」
> 本来写了一个 `dependabot-approve.yml`，靠 `pull_request_target` 事件拿写权限，
> 用 GitHub App 的 installation token 提交 approve。但这个事件在本仓库
> **启动阶段就被拒**（`startup_failure`，连 job 都不创建、日志为空）。
>
> 已排除的可能：
> - 同一份 YAML 换成 `pull_request` 触发 → **正常运行**，所以不是语法问题
>   （`actionlint` 也通过）
> - 去掉 `permissions` 块 → 仍然失败
> - 把 `if` 里的 `'dependabot[bot]'` 换成 `startsWith(...)` → 仍然失败
> - 用不含 workflow 改动的干净 PR 触发 → 仍然失败
> - 仓库已开启「Allow GitHub Actions to create and approve pull requests」
>
> 这是平台侧限制，改仓库里的文件解决不了。而且 `pull_request` 路线也不行：
> **Dependabot 触发的 `pull_request` 工作流拿不到 secrets**（与 fork PR 同等待遇），
> 没有 App 凭据就无法 approve。
>
> 所以这个工作流已删除 —— 留着只会给每个 PR 打一个必然失败的红叉。
> 依赖更新仍然只开 PR 不自动合并，人看一眼再合，本来就是想要的行为。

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
| `MAILANG_UPLOAD_DIR` | `./data/uploads` | 附件落盘目录；**不在数据库里**，备份会一并打包 |
| `MAILANG_BACKUP_INTERVAL_HOURS` | `24` | 定时备份间隔（仅 SQLite 进程内）；`0` 关闭 |
| `MAILANG_BACKUP_DIR` | `../backups` | 备份输出目录 |
| `MAILANG_BACKUP_KEEP` | `7` | 保留最近 N 份备份 |
| `MAILANG_BACKUP_PASSPHRASE` | 空 | 备份加密口令；留空 = 不加密（仅开发，生产会警告） |
| `MAILANG_TRASH_RETENTION_DAYS` | `30` | 回收站保留天数；**过期后永久清理，不可逆** |
| `MAILANG_RATE_LIMIT` | `on` | 限流开关；普通接口 60/分、生成接口 30/分（按 IP） |
| `MAILANG_DEV_AUTH` | 未设置 | `off` 可关闭 dev 模式的鉴权（仅在完全可信环境调试） |
| `VITE_API_BASE` | `/api/v1` | 前端请求前缀（开发态由 Vite proxy 转发） |

### 健康检查端点

| 路径 | 语义 | 行为 |
| --- | --- | --- |
| `GET /livez` | **存活**（liveness） | 只证明进程还能应答，不碰数据库 |
| `GET /readyz` | **就绪**（readiness） | 真的 ping 一次数据库；连不上返回 `503` |
| `GET /healthz` | 兼容 | 静态 JSON，等价于旧的 `/healthz`，保持向后兼容 |

> [!NOTE] 为什么要分开
> 数据库抖动时，正确的反应是**摘掉这个实例的流量**，而不是重启进程。
> 一个探针混用两种语义，就只能二选一地做错。
> 容器 `HEALTHCHECK` 打的是 `/livez`；编排层的 readinessProbe 应打 `/readyz`。

---

## 排错

下面每一条都是本项目**实际踩过**的坑，不是从模板里抄的。按「现象」查。

### 启动与部署

**服务拒绝启动，日志说配置校验失败**

`MAILANG_ENV=prod` 时有三项硬校验，不满足直接退出：

| 变量 | 要求 |
| --- | --- |
| `MAILANG_SECRET_KEY` | ≥16 字符，且不能是 `.env.example` 里的开发占位值 |
| `MAILANG_AUTH_TOKEN` | ≥16 字符（为空等于所有接口完全开放） |
| `MAILANG_ALLOWED_ORIGINS` | 逗号分隔的具体域名，不能含 `*` |

```bash
openssl rand -hex 24   # 生成密钥
export MAILANG_SECRET_KEY=<上面生成的值>
```

**nginx 容器启动就崩，日志 `host not found in upstream "mailang-server"`**

nginx 在**启动时**解析 `proxy_pass` 里的静态主机名。后端容器还没就绪就退出，
`depends_on` 只保证启动顺序、不保证后端能接受连接。

仓库里的 `deployments/nginx.conf` 已经改好了（用变量 + `resolver 127.0.0.11`
把解析推迟到请求时）。如果你是改过配置后重现的，检查这两行是否还在。

**nginx 报 `[emerg] getpwnam("nginx") failed` 或权限相关错误**

容器已改为非 root 运行（nginx uid 101）。主配置里**不能**有 `user nginx;` 指令
——非 root 启动时该指令本身就是报错源。Dockerfile 里已用 `sed` 删掉它。

**后端首次上传图片报 EACCES**

`MAILANG_UPLOAD_DIR` 指向的目录必须存在且属主正确。Dockerfile 已预建
`/app/data/uploads` 并 `chown` 给 mailang 用户；自己改路径时要一并处理。

**前端能开但所有接口 401**

开了 `MAILANG_AUTH_TOKEN` 之后，浏览器要带上它：

```js
// 浏览器控制台执行一次
localStorage.setItem('mailang_token', '<你的 MAILANG_AUTH_TOKEN>')
```

**`make dev` 起前端时端口变成 5174**

5173 被别的项目占了，Vite 自动顺延。以终端输出为准，不是错误。

### 数据库与迁移

**报 `go: go.mod requires go >= 1.2X.0`**

`go.mod` 的 go 指令高于 Dockerfile 的基础镜像版本（`golang:1.24-alpine`）。
两者必须同步升。这正是不让 Dependabot 自动提 `go` 指令跨大版本的原因。

**Docker 构建上下文过大 / 构建很慢**

确认 `.dockerignore` 生效。它排除了 `node_modules`、`dist`、`data`、`backups` 等。

**本地 SQLite 想重置**

```bash
make reset-db   # 删库，重启后重建演示数据
```

### 备份与恢复

**备份文件是明文的，里面有全部对话**

`MAILANG_BACKUP_PASSPHRASE` 没配。生产环境该变量未设置会拒绝启动；
开发环境只打警告。

**恢复时报口令错误 / 解不开**

备份口令与备份文件必须**分开保管**。口令丢了，那份备份就永远恢复不了
（分块 AES-GCM，没有后门）。

**恢复后历史图片全 404**

只恢复了 `.db`，漏了附件。附件不在数据库里，是磁盘文件。用 `scripts/backup.sh`
做的备份会把两者打成同一个 tar.gz；手工备份时别忘了 `MAILANG_UPLOAD_DIR`。

**回收站里的东西突然没了**

`MAILANG_TRASH_RETENTION_DAYS`（默认 30 天）到期会**永久清理，不可逆**。
备份是你唯一的退路。

### 附件与图片

**消息气泡里图片显示成裂图**

附件下载接口需要 `Authorization: Bearer`，而 `<img src>` 带不上请求头。
前端用「带 token fetch → blob URL」解决。如果你自己写了渲染，要照这个做，
不要把 token 放进查询串。

**图片上传后被拒绝，提示模型不支持视觉**

模型的视觉能力位没声明。在「设置 → 模型」里确认该模型配了 Vision 能力，
或换一个支持视觉的模型。

**照片存成 PNG 后反而变大了**

PNG 对照片压缩率极差。服务端已做处理：无 alpha 通道时自动转 JPEG。
如果你绕过服务端缩放自己存图，会遇到这个问题。

### CI 与发布

**工作流在启动阶段就失败（`startup_failure`），日志是空的**

两种可能：

1. `jobs.<id>.if` 里引用了 `secrets` —— GitHub 不允许，整个工作流在求值阶段就失败、
   连 job 都不创建。Secret 检查要放到 step 级。
2. 用了 `pull_request_target` 且被平台拒（本仓库实测如此，详见上方 CI 一章）。

**CI 的 shell 脚本报 `unterminated regexp`**

CI 跑的是 **mawk**，不是 macOS 的 BWK awk。`\[` 这类转义在两者行为不同。
在本机能过不代表 CI 能过。用 `index()` 之类的纯字符串查找，避开正则转义。

**多架构镜像构建极慢（20 分钟以上）**

如果 Dockerfile 让前端/QEMU 模拟跑构建。仓库里的两个 Dockerfile 已改为
`--platform=$BUILDPLATFORM` 构建 + `GOARCH` 交叉编译（实测从 25 分钟降到约 1 分钟）。
自己改 Dockerfile 时注意保持这个模式。

**推送到 GitHub 报 403，但 `gh auth status` 显示已登录**

`~/.gitconfig` 里可能给 github.com 指定了 `gh auth git-credential`，而 `gh` 读的
环境变量 `GITHUB_TOKEN` 可能是个缺 `Contents: write` 的 token。检查：

```bash
printf 'protocol=https\nhost=github.com\n\n' | git credential fill
```

返回的密码与钥匙串里那枚是否一致？不一致就切换 helper：

```bash
git config --local credential.https://github.com.helper ''
git config --local --add credential.https://github.com.helper osxkeychain
```

---

## P0 验收

打开平台 → 新建 Bot → Bot 出现在列表与侧栏 → 点击 Bot 建会话 → 发消息 → SSE 流式返回 → 消息入库 → 刷新后会话与历史完整恢复 → 可停止生成、可重新生成、可切换模型。

以上路径已通过后端集成测试（`mailang-server/internal/modules/chat/service_test.go`）与浏览器实测覆盖。

逐项结论、证据与已知限制（真实供应商账户欠费等）见 [acceptance.md](mailang-docs/acceptance.md)。
