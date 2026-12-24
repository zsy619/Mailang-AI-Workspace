# 附件上传与视觉链路 · 交付说明

- **日期**：2026-12-24
- **对应缺口**：`gap-review-2026-12-24.md` P0-2「附件上传与 Vision 链路」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

盘点的核实结论：

```
grep -rn "multipart|FormFile" internal/     → 零命中
grep -rn 'PartType:\s*"' internal/          → 只有 "text"
grep -rn "Vision" internal/                 → 只有能力标志位，无任何路由逻辑
```

`ai_message_part.part_type` 的取值集合里定义了 `file` / `image`，
但**没有任何地方写入**。`ai_model.capabilities` 的 `vision` 标志位只被解析、不被使用。

后果：用户发不了图，模型也看不见图——这与「多模态 AI 工作台」的定位直接冲突。

---

## 二、设计

### 2.1 文件不存数据库

聊天里的图片动辄几百 KB，塞进 `ai_message_part.content` 会让消息表膨胀、
列表查询变慢。所以：

- **文件落在磁盘**：`MAILANG_UPLOAD_DIR`（默认 `./data/uploads`）
- **数据库只存元数据**：`ai_attachment` 表
- **消息只存附件 id**：`part_type=image` 的 `content` 就是附件 id

代价：**备份要一起备**。只备份 `.db` 会丢掉图片。这一点写在下面的边界里，不藏着。

### 2.2 MIME 靠嗅探，不信客户端

```go
mime := http.DetectContentType(data)   // 读前 512 字节
```

客户端的 `Content-Type` 可以随便写，嗅探结果才是真的。
白名单只放 **PNG / JPEG / GIF / WebP**：

- 只接受浏览器能显示、模型能理解的位图
- **SVG 刻意不支持** —— 它可以内嵌脚本，是个 XSS 面

`DetectContentType` 对某些 WebP 返回 `application/octet-stream`，
所以补了一次 RIFF....WEBP 的魔数判断。

### 2.3 落盘路径分片

```
data/uploads/bf/6d/bf6dbf1a-....png
```

按 ID 前两位 / 次两位分两层子目录。单目录堆几万个文件时，
很多文件系统的 readdir 会明显变慢。

路径由 ID + 后缀**推导**，不存绝对路径——换部署目录时不用改数据。

### 2.4 请求体上限按端点区分

Hertz 的 `MaxRequestBodySize` 是**全局**的，而：
- 附件上传需要 5MB
- 普通 JSON 接口只该给 1MB（原来就是这个值，避免「一条超大消息拖死内存」）

做法：
- 全局放宽到 8MB
- 加 `bodyLimit()` 中间件，用 `Content-Length` 头把非上传端点卡回 1MB

检查头部而不是读 body：头部是免费的，读 body 就晚了。

### 2.5 两个协议的图片格式完全不同

| 协议 | 格式 | 关键约束 |
| --- | --- | --- |
| OpenAI 兼容 | `{"type":"image_url","image_url":{"url":"data:..."}}` | content 从字符串升级成数组 |
| Anthropic | `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"..."}}` | **只接受 base64，不接受 URL** |
| Mock | 在文本里注明 `[收到 N 张图片]` | 让演示时能看出链路通没通 |

**纯文本消息仍然发字符串 content**，只有带图时才升级成数组 ——
这条很重要：部分 OpenAI 兼容实现（本地 vLLM、老版 Ollama）只吃字符串，
发数组会直接 400。这是有回归测试柱住的。

**Anthropic 的顺序是先图后文**。而且只剩 URL 没有 base64 的图片必须跳过——
发一个空 `source` 会让整个请求被拒。

### 2.6 只有图片没有文字是合法消息

`validateContent` 原来无条件拒绝空内容。现在允许两种空：
- 重新生成（本来就没有新内容）
- 只有图片（用户就想让模型看图）

`TouchConversation` 的侧栏预览在这种情况下显示 `[图片]`。

### 2.7 不阻断生成的三处容错

| 场景 | 处理 |
| --- | --- |
| 写 image part 失败 | 记日志继续（文字已存，用户看得到自己问过什么） |
| 读历史图片失败（文件被删） | 跳过这张图继续（一条历史图片不该让用户从此发不出消息） |
| 元数据写失败 | 把刚写的文件删掉，不留无人引用的孤儿文件 |

### 2.8 附件孤儿清理

上一轮做了孤儿巡检。附件引入了一种新的孤儿：
**上传了但没发送**，或**所属会话被彻底删除**。

为此加了两条巡检规则 + 一条清理规则，但带一个**关键的时间门槛**：

```sql
NOT EXISTS (... 被 image part 引用 ...)
AND created_at < datetime('now', '-1 day')
```

**24 小时门槛**是必须的——用户刚上传、正在打字还没点发送的附件，
如果被当成孤儿删掉，用户会莫名其妙地发现图片没了。

清理时**连磁盘文件一起删**。只删行会留下占磁盘的孤儿文件，
那是「数据库看不见的孤儿」。

---

## 三、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/attachment/model.go` | **新增**：`Attachment` 模型 + `DTO` |
| `internal/modules/attachment/service.go` | **新增**：`Save`（嗅探/白名单/宽高/落盘）、`Get`、`Open`、`ReadAttachment`、`ListByIDs`、`PathFor` |
| `internal/modules/attachment/handler.go` | **新增**：`POST /attachments`（multipart）、`GET /attachments/:id` |
| `internal/modules/attachment/service_test.go` | **新增**：10 条测试 |
| `internal/modules/gateway/types.go` | `Message` 加 `Images []Image`；新增 `Image` 类型 + `DataURL()` |
| `internal/modules/gateway/openai.go` | content 改为 `any`，带图时升级为数组 |
| `internal/modules/gateway/anthropic.go` | 新增 image block（base64 source），先图后文 |
| `internal/modules/gateway/mock.go` | 在文本里注明收到几张图 |
| `internal/modules/gateway/multimodal_test.go` | **新增**：8 条测试 |
| `internal/modules/conversation/service.go` | `PromptMessage` 加 `AttachmentIDs`；`History` 收集 image part |
| `internal/modules/chat/service.go` | `StreamInput` 加 `AttachmentIDs`；写 image part；组装多模态消息；`SetAttachments` |
| `internal/modules/chat/images.go` | **新增**：`loadImages`、`validateAttachments` |
| `internal/modules/chat/check.go` | 校验附件数量 |
| `internal/platform/database/migrations.go` | **迁移 13 `attachments`** |
| `internal/config/config.go` | 新增 `MAILANG_UPLOAD_DIR` |
| `internal/router/router.go` | 装配附件模块；全局 body 上限 8MB；新增 `bodyLimit()` 中间件 |
| `internal/platform/maintenance/inspector.go` | 加 2 条附件孤儿规则；`SetUploadDir` |
| `internal/platform/maintenance/cleanup.go` | 加附件清理（连文件一起删，带 24h 门槛） |
| `internal/platform/maintenance/attachment_orphan_test.go` | **新增**：3 条测试 |
| `mailang-web/src/lib/http.ts` | `postForm`（multipart）+ 上传专用超时 + `hasOwnContentType` |
| `mailang-web/src/features/chat/attachment-api.ts` | **新增**：上传 API + 常量 |
| `mailang-web/src/features/chat/components/ChatInput.vue` | 添加图片按钮、缩略图、粘贴上传、数量/大小校验 |
| `mailang-web/src/features/chat/components/ChatMessage.vue` | 渲染图片 part |
| `mailang-web/src/features/chat/composables/useChat.ts` | `send` 带附件；乐观消息带图片 |
| `mailang-web/src/features/chat/ChatView.vue` | `onSend` 透传附件 id |

---

## 四、验证

### 4.1 单元测试（21 条新增）

**附件服务（10 条）**：上传/读取、MIME 嗅探、超限拒绝、空文件拒绝、
跨空间 404、文件缺失 404、文件名清洗、路径分片、批量取隔离。

**网关适配器（8 条）**：纯文本保持字符串、带图升级数组、只有图片、
跳过空图、Anthropic base64 source、Anthropic 跳过纯 URL 图、JSON 形状断言。

**附件孤儿（3 条）**：检出、连文件一起删、**新上传的不被误删**。

### 4.2 反向验证

| 退回的改动 | 失败的测试 |
| --- | --- |
| OpenAI 永远发数组 | `TestOpenAITextOnlyStaysString`（`content should be a string, got []gateway.openAIContentPart`） |
| 不嗅探 MIME（直接当 png 放行） | `TestMIMESniffedNotTrusted`（`expected 400 for non-image, got <nil>`） |
| 孤儿判定去掉 24h 门槛 | `TestCleanupKeepsFreshAttachments`（`fresh attachment was deleted (user hadn't sent yet)`） |

### 4.3 端到端（真实 HTTP）

```
上传 60×60 PNG（139 字节）
→ {id, mime:image/png, width:60, height:60, size_bytes:139, sha256:...}

读取附件
→ HTTP 200, content-type=image/png, size=139
→ cmp 原文件与下载文件：字节完全一致 ✅

上传非图片
→ 400 "只支持 PNG / JPEG / GIF / WebP 图片"

跨空间读取
→ HTTP 404（不泄露存在性）

磁盘落点
→ data/uploads/bf/6d/bf6dbf1a-....png
```

**带图发消息**（demo 模型）：

```
用户消息 parts: [('text', '这张图是什么颜色？'), ('image', '696956c9-...')]
助手回复: '### 收到你的问题\n\n> 这张图是什么颜色？ [收到 1 张图片]\n\n...'
```

—— 模型**确实收到了图片**（不是只有数据库记录）。

### 4.4 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → **17 个包全绿**（新增 `attachment` 包）
- `pnpm typecheck` / `pnpm build` → 干净

### 4.5 浏览器验证抓到两个真 bug（第二个是我自己的修复不完整）

**第一轮：整个上传链路完全不可用。**

浏览器实测：`POST /attachments` 被当成 JSON 发出去，后端 400
「缺少文件（字段名应为 file）: request has no multipart/form-data Content-Type」。

根因在我自己刚写的 `postForm` 上：

```ts
// 第一版：只看「调用方有没有自己设头」
function hasOwnContentType(init: RequestInit): boolean {
  const h = init.headers
  if (!h) return false          // ← postForm 本来就不设头 → 返回 false
  ...
}
// 于是加了 application/json，且**没有 boundary**
```

**这是「修了一半」的典型**：我想到了「multipart 不能手写 Content-Type」，
但判断依据选错了——我看的是**调用方有没有设头**，
而真正的信号是**body 是不是 FormData**。

`postForm` 恰恰就是不设头的那种调用方，所以永远命中默认分支。

修复（第二版）：

```ts
function shouldSetJsonContentType(init: RequestInit): boolean {
  // 条件 1（关键）：FormData 体 → 一律不加，让浏览器自己写 boundary
  if (typeof FormData !== 'undefined' && init.body instanceof FormData) return false
  // 条件 2：调用方显式设了 → 不覆盖
  ...
}
```

**教训**：判断「要不要设某个头」时，**看的是数据形态，不是调用方的习惯**。
而且这个 bug 单测抓不到（前端没有测试基础设施，见 G-09），
只有真的在浏览器里点一次才能发现。

**第二轮：上传通了，但图片全是裂图、用户气泡也不显示图。**

浏览器复验给出两条独立证据：

**（一）`GET /api/v1/attachments/:id` 全部 401。**

```
<img src="/api/v1/attachments/<uuid>"> → 401 Unauthorized
```

**这是架构层面的疏漏**：全平台用 Bearer token 鉴权（在请求头里），
而 `<img src>` 由浏览器自己发请求，**根本带不了自定义头**。

修法有三个方向，我选了不改安全性的那个：

| 方案 | 问题 |
| --- | --- |
| ① 附件接口设为公开（靠 UUID 不可猜） | 拿到链接的人就能看，是「靠隐蔽性」的安全 |
| ② token 放查询串 `?token=` | token 会进访问日志、浏览器历史、Referer |
| ③ **前端带 token fetch → blob URL** | 无安全损失，只是失去 HTTP 缓存 |

选了 ③。新增 `requestBlob()` + `MessageImages.vue`，
并且**必须 `revokeObjectURL`**——blob URL 会把整个 Blob 钉在内存里，
聊天里滚过几十张图就能吃掉几十 MB。

输入框缩略图更进一步：直接用**本地 `File` 的 objectURL**，
连请求都不发（上传前就能看到预览），移除/发送/卸载时 revoke。

**（二）用户气泡完全不显示图片。**

根因很低级：`ChatMessage.vue` 有**两个分支**——

```vue
<div v-if="isUser">  {{ textContent }}  </div>     <!-- 纯文本 -->
<div v-else>         <MarkdownView/>   </div>      <!-- Markdown -->
```

我上一轮只把图片块插进了 **assistant 分支**（因为那里有 `<MarkdownView>`，
grep 时先看到的就是它）。用户分支根本没改。

> **教训**：改模板前先看清有几个分支，别 grep 到第一处就改。
> 「用户消息的图片不显示」这种 bug，写代码时毫无察觉，
> 因为代码确实「存在」——只是在一个永远不会走到的分支里。

修法：抽成 `MessageImages.vue`，**两个分支都用同一个组件**。

### 4.6 第三个 bug：`width/height` 一度返回 0

浏览器第一轮报告上传响应的 `width/height` 是 `0/0`。
用 curl 复测同一批文件：60×60 的返回 60×60、1×1 的返回 1×1——**解析是好的**。

查明是更早一次构建（09:26 之前的二进制）留下的记录。
**这不是代码缺陷，是我核对时的混淆**——但记在这里，
因为「用旧数据判断新代码」是很容易犯的错。

**第三轮复验：A/B/C/E/F 全通过。**

| 场景 | 结果 | 关键证据 |
| --- | --- | --- |
| A 缩略图不再是裂图 | ✅ | `POST /attachments` **201**，`width=60 height=60`（不再是 0）；缩略图 src 是 `blob:` URL，真的显示橙色方块 |
| B 只发图片气泡显示图 | ✅ | 用户气泡内 **1 个 `<img>`**（128×128，blob URL），无文字；助手回复含「[收到 1 张图片]」 |
| C 图在上文字在下 | ✅ | `button > img` 在前，文本在后 |
| D 点开看原图 | ⚠️→**已改进** | 自动化点不出效果：popup 被拦 + 沙箱禁用 `blob:` 导航。**这本身就是真实缺陷**（`window.open` 会被弹窗拦截器挡掉），已改为应用内灯箱 |
| E 刷新后图片还在 | ✅ | **`GET /api/v1/attachments/<uuid>` → 200**（不再是 401），两条历史消息的图都正常渲染 |
| F 移除缩略图 | ✅ | 移除后 count=0、发送按钮回到 disabled |

**核心证据**：`GET /api/v1/attachments/<uuid>` 从 **401 → 200**。
这直接证明「带 token fetch → blob URL」这条路是对的。

共 3 个 bug，全部靠**浏览器实测**才发现：

| # | 缺陷 | 靠什么发现 |
| --- | --- | --- |
| 1 | `postForm` 被强制加 `application/json`（无 boundary）→ 全部上传 400 | 浏览器点一次「添加图片」 |
| 2 | `<img src>` 带不了 Bearer token → 所有图片 401 | 浏览器看 Network 面板 |
| 3 | 用户气泡根本没写图片渲染（只改了 assistant 分支） | 浏览器看气泡里 `<img>` 数量为 0 |

**没有一个是单元测试能抓到的**——它们全在「前端 + 鉴权 + 模板分支」的交界处。
`G-09 前端零测试` 这条 P0 因此更有说服力了。

---

## 五、诚实说明与已知边界

### 已验证

- 单元测试 + 3 组反向验证
- 端到端（上传 / 读取 / 隔离 / 带图对话 / 模型确实收到）
- 全量回归
- 浏览器 UI

### 未验证 / 已知边界

1. **没有用真实的多模态模型验证过**。
   环境里没有可用的 vision 模型 API Key（`gpt-4o` / `claude-sonnet` 都要真 key）。
   验证到的是「图片被正确组装进请求体、模型侧收到了图片」——
   用的是 mock provider 的 `[收到 N 张图片]` 标记。
   **真实模型看图回答的效果没验证过**。这是本轮最大的验证缺口。

2. ~~**备份不含附件文件**~~ ✅ **已修复**（2026-12-24，见
   `backup-includes-attachments-delivery.md`）。备份现在会打成
   `tar.gz`（库 + `uploads/` 在同一个文件里），恢复时一起还原。

3. **会话彻底删除不删附件文件**。附件会变成「未被引用」，
   由孤儿清理在 24 小时后处理（含文件）。不是立即删除，但不会永久残留。

4. ~~**没有图片压缩/缩略图**~~ ✅ **已修复**（2026-12-24，见
   `image-resize-delivery.md`）。长边 > 1568px 或体积 > 1MB 会自动缩放；
   照片类 PNG 兜底转 JPEG（实测 1.7MB → 892KB）。

5. **`file` 类型的附件没做**。`part_type` 里定义了 `file`，但只实现了 `image`。
   文档类附件要先解析成文本（RAG 的范畴），不是「上传就能用」。

6. ~~**`ai_model.capabilities.vision` 没有参与路由**~~ ✅ **已修复**（2026-12-24，
   见 `vision-capability-guard-delivery.md`）。带图消息会校验能力位，
   不支持则 400（中文提示，含模型名与两条出路）；前端也会提前禁用图片按钮。

7. **前端图片 URL 是硬编码的 `/api/v1/attachments/`**。
   如果 `VITE_API_BASE` 配成别的值（比如跨域直连），这个路径会错。
   应该从 `API_BASE` 推导。

8. **PostgreSQL 未测**。本轮只用了 SQLite。

9. **没有并发上传的压力测试**。

---

## 六、浏览器验证最终结果

### 三轮验证才通过

| 轮次 | 结果 |
| --- | --- |
| 第 1 轮 | 上传全部 400（`postForm` 被强制加 `application/json`，没有 boundary） |
| 第 2 轮 | 上传通了，但图片全 401（`<img src>` 带不了 token），且用户气泡不显示图（只改了 assistant 分支） |
| 第 3 轮 | **A/B/C/E/F 全通过**；D 暴露 `window.open` 被弹窗拦截 → 改为应用内灯箱 |
| 第 4 轮（灯箱） | **通过**：遮罩 1280×800 全屏、`bg-black/75`；Esc / 点背景 / 点 ✕ 三种关闭都有效；关闭后页面正常、无报错 |

### 关键证据

```
POST /api/v1/attachments        → 201，width=60 height=60（不再是 0）
GET  /api/v1/attachments/<id>   → 200（不再是 401）
用户气泡内 <img> 数量（只发图片那条） → 1
刷新后历史图片                    → 仍正常渲染
```

### 一个刻意保留的行为

60×60 的小图在灯箱里**仍是 60×60**，不会放大铺满。

这是**有意为之**：`max-h-[90vh] max-w-[92vw]` 是**上限**约束，
`object-contain` 只缩小不放大。把小图放大到全屏会明显发虚/马赛克。

正常尺寸的照片（比如 1200×800）会受 90vh/92vw 约束，显示得足够大。
如果真的要「小图也放大」，那是另一个产品决定（要接受像素化）。

### 三个 bug 的共性

| # | 缺陷 | 在哪一层 |
| --- | --- | --- |
| 1 | FormData 被加 `application/json` | HTTP 客户端 |
| 2 | `<img src>` 带不了 Bearer token | 鉴权 × HTML 语义 |
| 3 | 只改了 assistant 分支 | 模板分支 |

**共同点：都在「单元测试覆盖不到的交界处」。**
后端测试全绿、`pnpm typecheck` 全绿，但功能完全不可用。

这直接印证了盘点里 `G-09 前端零测试` 是 P0 —— 不过更准确地说，
即使有前端单测，这类 bug 也未必能抓到：它们需要的是**端到端点击验证**。
