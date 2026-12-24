# 排错手册

面向「东西不工作，我想知道为什么」的场景。按**现象**查，不按模块查。

> 这里的每一条都来自本项目实际踩过的坑，不是从模板里抄的。
> 现象描述尽量用你会在终端/日志里**真正看到**的那句话。

---

## 快速定位

| 你看到的 | 去哪一节 |
| --- | --- |
| 服务拒绝启动，说配置校验失败 | [启动与部署](#服务拒绝启动日志说配置校验失败) |
| nginx 容器起来就退出 | [nginx 启动即崩](#nginx-容器启动就崩日志-host-not-found-in-upstream-mailang-server) |
| 所有接口返回 401 | [前端能开但接口全 401](#前端能开但所有接口-401) |
| 上传图片报权限错误 | [后端首次上传 EACCES](#后端首次上传图片报-eacces) |
| 构建报 go 版本不够 | [go.mod 版本冲突](#构建报-requires-go-版本不够) |
| 恢复备份后图片全 404 | [恢复后图片 404](#恢复后历史图片全-404) |
| 回收站里的东西不见了 | [回收站永久清理](#回收站里的东西突然没了) |
| 消息里图片是裂图 | [裂图](#消息气泡里图片显示成裂图) |
| CI 报 `unterminated regexp` | [mawk](#ci-的-shell-脚本报-unterminated-regexp) |
| 镜像构建要 20 分钟以上 | [多架构极慢](#多架构镜像构建极慢20-分钟以上) |
| push 报 403 但 gh 已登录 | [推送 403](#推送到-github-报-403但-gh-auth-status-显示已登录) |
| 搜索搜不到东西 | [搜索语义](#搜索搜不到预期结果) |

---

## 启动与部署

### 服务拒绝启动，日志说配置校验失败

`MAILANG_ENV=prod` 时有三项**硬校验**，不满足直接退出（不是警告）：

| 变量 | 要求 |
| --- | --- |
| `MAILANG_SECRET_KEY` | ≥16 字符，且不能是 `.env.example` 里的开发占位值 |
| `MAILANG_AUTH_TOKEN` | ≥16 字符（为空等于所有接口完全开放） |
| `MAILANG_ALLOWED_ORIGINS` | 逗号分隔的具体域名，不能含 `*` |

```bash
export MAILANG_SECRET_KEY=$(openssl rand -hex 24)
export MAILANG_AUTH_TOKEN=$(openssl rand -hex 24)
export MAILANG_ALLOWED_ORIGINS=https://your-domain.example
```

为什么这么严：这三项任意一个缺失，等于把「所有对话内容」暴露在公网。
宁可启动失败，不要静默地带着不安全配置跑起来。

### nginx 容器启动就崩，日志 `host not found in upstream "mailang-server"`

```
nginx: [emerg] host not found in upstream "mailang-server" in /etc/nginx/conf.d/default.conf:44
```

**原因**：nginx 在**启动时**就解析 `proxy_pass` 里的静态主机名。
后端容器此刻还没起来（`depends_on` 只保证启动顺序，不保证后端能接受连接），
解析失败 → nginx 直接退出 → 容器进 CrashLoop。

**仓库里已修好**：`deployments/nginx.conf` 用变量 + `resolver 127.0.0.11`
把解析推迟到请求时：

```nginx
resolver 127.0.0.11 valid=10s ipv6=off;

location /api/ {
    set $upstream mailang-server:8787;
    proxy_pass http://$upstream;
    ...
}
```

如果你改过配置又重现了，检查这两行是否还在。注意 `$upstream` 这个变量名必须
在**每个** `location` 里各自 `set`（nginx 的 `set` 作用域是 location）。

### nginx 报 `[emerg] getpwnam("nginx") failed` 或权限相关错误

容器已改为**非 root 运行**（nginx uid 101）。主配置里**不能**有 `user nginx;`
指令 —— 非 root 启动时该指令本身就是报错源。

Dockerfile 里已用 `sed` 删掉它，并断言删除成功：

```dockerfile
sed -i '/^[[:space:]]*user[[:space:]]/d' /etc/nginx/nginx.conf && \
! grep -qE '^[[:space:]]*user[[:space:]]' /etc/nginx/nginx.conf
```

顺带一个容易踩的顺序坑：`chown` 必须在 `COPY` **之后**。否则 COPY 会把
文件属主覆盖回 root，非 root 运行时 nginx 连日志都写不了。

### 后端首次上传图片报 EACCES

`MAILANG_UPLOAD_DIR` 指向的目录必须存在且属主正确。
Dockerfile 已预建 `/app/data/uploads` 并 `chown` 给 mailang 用户（uid 10001）：

```dockerfile
mkdir -p /app/data/uploads && chown -R mailang:mailang /app
```

自己改路径时要一并处理，否则容器启动正常、第一次上传才炸。

### 前端能开但所有接口 401

开了 `MAILANG_AUTH_TOKEN` 之后，浏览器要带上它：

```js
// 浏览器控制台执行一次（存在 localStorage）
localStorage.setItem('mailang_token', '<你的 MAILANG_AUTH_TOKEN>')
```

或者由你的网关统一注入 `Authorization: Bearer <token>` 请求头。

### `make dev` 起前端时端口变成 5174

5173 被别的项目占了，Vite 自动顺延到 5174+。**不是错误**，以终端输出为准。

### 容器起来了但 `/readyz` 一直 503

`/readyz` 会真的 ping 一次数据库。503 说明连不上库，检查：

- PostgreSQL 容器是否 healthy（`docker compose ps`）
- `MAILANG_DB_DSN` 里的 host/user/password 是否匹配 compose 里的 postgres 配置
- 数据卷是否被删过（`pgdata` 卷不存在时 PG 会重建空库，但连接凭据仍要对）

注意 `/livez` 和 `/readyz` 是**故意分开**的：`livez` 不碰库（进程活着就行），
`readyz` 才查库。数据库抖动时正确的反应是摘流量（readyz 失败）而不是重启进程。

---

## 数据库与迁移

### 构建报 requires go 版本不够

**原因**：`go.mod` 的 go 指令高于 Dockerfile 基础镜像的 Go 版本。

```
go: go.mod requires go >= 1.25.0 (running go 1.24.13; GOTOOLCHAIN=local)
```

`deployments/Dockerfile.server` 固定 `golang:1.24-alpine`，两者必须同步升。

这正是不让 Dependabot 自动提 `go` 指令跨大版本的原因 —— 它改 `go.mod`
但不会改 Dockerfile，PR 合进去构建就废了。

### Docker 构建上下文过大 / 构建很慢

确认 `.dockerignore` 生效。它排除了 `node_modules`、`dist`、`bin`、`data`、
`backups`、`.db`、`.env`、`mailang-docs` 等。

一个容易忽略的点：`**/data` 也很关键 —— 附件目录可能很大。

### 本地 SQLite 想重置

```bash
make reset-db   # 删库，重启后重建演示数据
```

### 迁移按什么顺序执行

**按 `migrations()` 列表的顺序，不是按版本号排序。** 这是个真实的坑：
我曾把 v15 插在 v14 前面，导致 v15 先跑、v14 的表还不存在。

新增迁移时把结构体追加到列表**末尾**，并确认 `Version` 递增。

---

## 备份与恢复

### 备份文件是明文的，里面有全部对话

`MAILANG_BACKUP_PASSPHRASE` 没配。

- 生产环境：该变量未设置会**拒绝启动**
- 开发环境：只打警告，备份是明文

备份里是全部对话内容（API Key 倒是 AES-GCM 密文）。

### 恢复时报口令错误 / 解不开

备份口令与备份文件必须**分开保管**。口令丢了，那份备份就永远恢复不了 ——
分块 AES-GCM 没有后门，没有「管理员密钥」可以绕过。

### 恢复后历史图片全 404

**只恢复了 `.db`，漏了附件。** 附件不在数据库里，是磁盘文件。

`scripts/backup.sh` 做的备份会把库与附件打成同一个 tar.gz；
手工备份时别忘了 `MAILANG_UPLOAD_DIR`。

> 备份加密时，附件与库一起加密；解包顺序是先解密、再按库+附件分别还原。

### 回收站里的东西突然没了

`MAILANG_TRASH_RETENTION_DAYS`（默认 30 天）到期会**永久清理，不可逆**。

备份是你唯一的退路。清理逻辑在 `internal/platform/maintenance/`，
启动时先跑一次、之后每 6 小时一次。

---

## 附件与图片

### 消息气泡里图片显示成裂图

**原因**：附件下载接口需要 `Authorization: Bearer`，而 `<img src>` 带不上请求头。

三种方案，只有一种对：

| 方案 | 问题 |
| --- | --- |
| `<img src="/api/v1/attachments/xxx">` | 401，带不上 token |
| `<img src="...?token=xxx">` | token 进 URL → 日志、 Referer、浏览器历史全泄露 |
| **带 token fetch → blob URL** | ✅ 当前做法 |

前端实现在 `features/chat/attachment-api.ts` + `MessageImages.vue`。
自己写渲染时照这个做。

### 图片上传后被拒绝，提示模型不支持视觉

模型的视觉能力位没声明。在「设置 → 模型」里确认该模型配了 Vision 能力，
或换一个支持视觉的模型。

> 这是**故意**拦的：不拦的话请求会打到上游、被供应商拒绝，
> 用户看到的是一个含糊的 400，比本地拦下难排查得多。

### 照片存成 PNG 后反而变大了

PNG 对照片压缩率极差（实测 1.70MB → 3.07MB）。

服务端已做处理：**无 alpha 通道时自动转 JPEG**（修完 1.70MB → 892KB）。
如果你绕过服务端缩放自己存图，会遇到这个问题。

### 缩放了但字节数变大了

判据是**像素**不是字节。像素从 300 万降到 82 万、字节涨了 217 是正常现象 ——
token 消耗跟像素走，不跟字节走。所以不要加「缩完更大就不缩」的守卫。

---

## 搜索搜不到预期结果

搜索的语义是 **子串匹配**（`LIKE '%q%'`），不是分词。

### 搜两个汉字搜不到

不应该发生。trigram 分词器按 3 字符窗口切，2 字查询一个都命中不了 ——
所以这类查询**必须**走纯 LIKE 退路。若真的搜不到：

1. 确认语料里真有这两个字连在一起（不是跨词出现的）
2. 检查 FTS 触发器是否完好（`ai_bot_fts_ai/ad/au`），坏了会导致粗筛漏新数据

### 搜 `100%` 搜出一堆无关结果

`%` `_` `\` 必须被转义成字面量。检查是否用了 `search.LikePattern()`
（它负责转义）而不是自己拼 `"%"+q+"%"`。

### 搜 `foo-bar` 结果很奇怪

FTS5 会把 `-` `*` `OR` `NEAR` 当语法解析。`search.FTSPhrase()` 会把查询
包成带引号的短语，避免这个问题。

> [!IMPORTANT] 两阶段的分工
> FTS 索引只做**粗筛**（缩小候选集），最终结果永远由 LIKE 精筛决定。
> 所以粗筛何时失效（查询太短、索引缺失、驱动不支持、命中集过宽）
> 都不影响正确性 —— 一律退回纯 LIKE。

---

## CI 与发布

### 工作流在启动阶段就失败（`startup_failure`），日志是空的

两种可能：

1. **`jobs.<id>.if` 里引用了 `secrets`** —— GitHub 不允许。整个工作流在
   求值阶段就失败，连 job 都不会创建（API 返回 `total_count: 0`），日志也是空的。
   Secret 检查要放到 step 级。
2. **`pull_request_target` 被平台拒** —— 本仓库实测如此。`startup_failure`
   且日志为空，而同一份 YAML 换成 `pull_request` 就能跑。

判断方法：看运行记录的 `event` 字段。若你只声明了 `pull_request_target`
但显示 `event: push`，那是 GitHub 对无法求值的工作流的兜底。

### CI 的 shell 脚本报 `unterminated regexp`

```
awk: cmd. line:3:   inblock && /^## \[/ { exit }
                    ^ unterminated regexp
```

**原因**：CI 跑的是 **mawk**，不是 macOS 的 BWK awk。`\[` 这类转义在两者
行为不同。在本机能过不代表 CI 能过。

**解法**：用 `index()` 之类的纯字符串查找，避开正则转义。

```awk
# 不要这样（mawk 会炸）
$0 ~ "^## \\[" tag "\\]"

# 这样
index($0, "## [" tag "]") == 1
```

验证方法：在 alpine 容器里跑（它有 mawk）：

```bash
docker run --rm -v "$PWD:/w" -w /w alpine:3.20 sh -c '<你的脚本>'
```

### 多架构镜像构建极慢（20 分钟以上）

**原因**：让 buildx 在**每个架构上各跑一遍**完整构建。arm64 走 QEMU 模拟
执行 `pnpm install` + `vite build`，极慢且缓存几乎不命中。

**仓库里的做法**（实测 25 分钟 → 约 1 分钟）：

| 镜像 | 做法 |
| --- | --- |
| 后端 | `FROM --platform=$BUILDPLATFORM` + `GOARCH=$TARGETARCH` 交叉编译 |
| 前端 | builder 阶段钉在 `$BUILDPLATFORM` —— 产物是架构无关的静态文件 |

QEMU 于是只用来跑最终镜像层（几乎不耗 CPU）。

自己改 Dockerfile 时注意保持这个模式，否则会退回每架构全量构建。

### 推送到 GitHub 报 403，但 `gh auth status` 显示已登录

**原因**：`~/.gitconfig` 可能给 github.com 指定了 `gh auth git-credential`，
而 `gh` 读的**环境变量** `GITHUB_TOKEN` 可能是个缺 `Contents: write` 的 token。
于是 git 永远拿那枚坏的去 push，即使钥匙串里存着可写的那枚。

检查两处凭据是否一致：

```bash
# git 实际会用的那个
printf 'protocol=https\nhost=github.com\n\n' | git credential fill

# 钥匙串里存的
security find-internet-password -s github.com -a <你的用户名> -w
```

两者不一致就切换 helper（只改本仓库，不动全局）：

```bash
git config --local credential.https://github.com.helper ''
git config --local --add credential.https://github.com.helper osxkeychain
```

### 发布 Release 时 `没能从 CHANGELOG.md 提取出 vX.Y.Z 的说明`

`CHANGELOG.md` 里没有对应版本的段落。版本号要**带 `v` 前缀**且格式一致：

```markdown
## [v0.1.0] - 2026-12-24
```

`release.yml` 按 `## [v0.1.0]` 这个字面量找段落，差一个字符都匹配不上。

---

## 还解决不了

收集这些信息再开 issue：

```bash
# 版本
git describe --tags --always
# 后端日志
make logs 2>&1 | tail -100
# 健康检查
curl -s localhost:8080/readyz | jq
# 数据库状态
curl -s -H "Authorization: Bearer $MAILANG_AUTH_TOKEN" \
  localhost:8080/api/v1/maintenance/inspect | jq
```

安全漏洞请走 [Security Advisory](https://github.com/zsy619/Mailang-AI-Workspace/security/advisories/new)，
不要放在公开 issue 里。
