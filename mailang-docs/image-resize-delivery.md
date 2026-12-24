# 服务端图片缩放 · 交付说明

- **日期**：2026-12-24
- **对应缺口**：`attachment-vision-delivery.md` 边界 4「没做服务端缩放」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

上一轮的边界原文：

> **没有图片压缩/缩略图**。原图直接落盘、直接发给模型。
> 手机拍的 5MB 照片会原样上传、原样编码成 base64（约 6.7MB）送给模型。
> **这会明显拖慢请求**，也更容易撞到供应商的图片大小限制。

三个具体代价：

| 代价 | 说明 |
| --- | --- |
| **慢** | base64 后体积再涨 33%，请求体到 6–7MB |
| **贵** | 多数供应商按图片**分辨率**计 token，4000px 的图很吃额度 |
| **可能被拒** | 供应商对图片尺寸有自己的上限 |

---

## 二、设计

### 2.1 阈值：长边 1568px / 1MB

1568px 是 Anthropic 官方建议的长边上限——超过这个尺寸不会增加识别精度，
只是白花 token。对 OpenAI 那一侧也合适。

### 2.2 只缩「确实超大」的图

小图**原样保留，字节完全一致**：重新编码会掉画质，PNG 重编码后还常常更大，纯亏。

判定：长边 > 1568 **或** 字节 > 1MB。

### 2.3 两条路径，判据不同

| 情况 | 处理 | 判据 |
| --- | --- | --- |
| **像素太多**（长边超限） | 降分辨率到长边 1568 | **像素**（token 成本跟像素走） |
| **像素不多但字节大** | JPEG/WebP → 降质量重编码；PNG/GIF → 不碰 | 字节 |

**为什么第二种不降分辨率**：像素本来就不多，再缩就是白白丢细节，
模型能看的信息变少了——那不是优化，是降级。

**为什么 PNG 不重编码**：PNG 是无损/索引色格式，重编码基本不减体积；
转 JPEG 会丢透明通道与锐利边缘。

### 2.4 格式策略

| 输入 | 输出 |
| --- | --- |
| PNG | PNG（保透明） |
| JPEG | JPEG q85 |
| WebP | 有 alpha → PNG；无 alpha → JPEG（Go 标准库不能编码 WebP） |
| GIF | **动画 GIF 完全不碰**（缩了只剩第一帧，是内容损失）；单帧 → PNG |

### 2.5 采样质量

`golang.org/x/image/draw` 的 **CatmullRom**（不是 ApproxBiLinear）：
缩小时不会出现明显的摩尔纹。

依赖代价：`go get golang.org/x/image@v0.24.0` —— 特意选了兼容 `go 1.23` 的版本。
（先试了 `@latest`（v0.49.0），它把 `go.mod` 的 Go 版本推到 **1.26**，
会与 Dockerfile 里的 `golang:1.24` 冲突，已回退。）

---

## 三、测试逼出来的两个设计错误

这两个都是**写测试时才发现的**，不是我想清楚的。

### 错误 1：体积超了也「缩」，但缩完还是同样像素

第一版：`oversized = 长边超 || 字节超`，然后统一走 `fitWithin(w,h,1568)`。

对一张 1400×1400、5.8MB 的噪声 PNG：长边没超，`fitWithin` 返回 **1400×1400**——
缩了个寂寞，白费 CPU，字节也没降（PNG 压不动）。

**修正**：分成两条路径。像素超限才降分辨率；只有字节超时走重编码。

### 错误 2：「缩完更大就不缩」的守卫与目的矛盾

第二版在降分辨率路径上加了个守卫：`if len(encoded) >= len(data) { 不缩 }`。

被 `TestResizePortraitOrientation` 打回来：一张 1000×3000 的合成图缩到 522×1568 后
**字节从 56766 涨到 56983**（原图的高频重复模式压缩率极高，缩完变平滑反而难压）。

但**像素从 300 万降到 82 万**——而 token 成本跟像素走，不看字节。

**修正**：降分辨率路径**不比较字节**。「缩不缩」的判据是像素。

### 错误 3（端到端才发现的）：照片存成 PNG，缩完反而大三倍

拿一张真实的 1.7MB / 3000×2000 PNG 实测：

```
原图   1,695,757 字节
缩完   3,070,529 字节   ← 按 PNG 编码，反而大 82%
```

**「为了省 token 把请求体撑大三倍」显然不可接受。**

**修正**：兜底规则——按原格式编码后如果仍 > 1MB，**且没有 alpha**（没有可丢的信息），
改用 JPEG q85。

修完同样的图：

```
原图   1,695,757 字节 (3000×2000)
缩完     892,911 字节 (1568×1045, JPEG)   ← 降 47%
```

有 alpha 的 PNG 仍然保持 PNG（宁可大也不丢透明）。

---

## 四、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/attachment/resize.go` | **新增**：`resizeIfNeeded`、`fitWithin`、`encodeFor`、`hasAlpha`、`isAnimatedGIF` |
| `internal/modules/attachment/resize_test.go` | **新增**：12 条测试 |
| `internal/modules/attachment/model.go` | 加 `Resized` / `OriginalWidth` / `OriginalHeight`（模型 + DTO） |
| `internal/modules/attachment/service.go` | `Save` 里接入缩放（算 sha256 与落盘之前） |
| `internal/modules/attachment/service_test.go` | 加 2 条（Save 层确实存的是缩过的版本） |
| `internal/platform/database/migrations.go` | **迁移 14 `attachment_resize_columns`** |
| `go.mod` / `go.sum` | 加 `golang.org/x/image v0.24.0` |
| `mailang-web/src/features/chat/attachment-api.ts` | `Attachment` 加三个字段 |
| `mailang-web/src/features/chat/components/ChatInput.vue` | 缩略图上标「已压缩」，hover 显示原始尺寸 |

---

## 五、验证

### 5.1 单元测试（14 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestResizeDownscalesOversizedPNG` | 3000×2000 → 长边 1568，等比，可解码 |
| `TestResizeKeepsSmallImageUntouched` | 小图**字节完全一致**，不重编码 |
| `TestResizeKeepsByteHeavyPNGUntouched` | 字节超但像素不超的 PNG → 不碰 |
| `TestResizeRecompressesByteHeavyJPEG` | 字节超的 JPEG → 降质量，**像素不变** |
| `TestResizeKeepsJPEGFormat` | JPEG 缩后仍是 JPEG |
| `TestResizePortraitOrientation` | 竖图以高为长边 |
| `TestResizeSkipsAnimatedGIF` | 动画 GIF 不动 |
| `TestResizeFallsBackToJPEGForHugePNG` | 照片类 PNG 兜底转 JPEG 并变小 |
| `TestResizeKeepsTransparentPNGAsPNG` | 有 alpha 不转 JPEG |
| `TestFitWithinEdgeCases` | 6 个边界（含极端长条图不产生 0px） |
| `TestHasAlpha` | 全不透明 vs 有一个透明像素 |
| `TestResizeToleratesUndecodableData` | 解不开的数据原样返回，不阻断上传 |
| `TestSaveDownscalesOversizedImage` | **Save 层**：磁盘上就是缩过的那份 |
| `TestSaveKeepsSmallImage` | **Save 层**：小图不标记 Resized |

### 5.2 反向验证（3 组）

| 退回的改动 | 失败的测试 |
| --- | --- |
| `fitWithin` 不缩放 | `TestResizeDownscalesOversizedPNG`（`long edge = 3000, want 1568`）、`TestResizePortraitOrientation`、`TestSaveDownscalesOversizedImage`（`stored width = 3000`） |
| 恢复「缩完更大就不缩」守卫 | `TestResizePortraitOrientation`（`expected resize`） |
| — | 另外：第一版的体积阈值测试跑出来是 **SKIP**（渐变图压得太好，到不了 1MB），说明那条测试是空转的——已改成噪声图 |

### 5.3 端到端

```
小图     60×60, 139 字节      → resized: false，字节不变
合成大图 3000×2000, 22KB      → resized: true, 1568×1045, PNG
照片大图 3000×2000, 1.70MB    → resized: true, 1568×1045, JPEG 892KB（降 47%）
```

迁移版本升到 **14**。

### 5.4 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → 17 个包全绿
- `pnpm typecheck` / `pnpm build` → 干净

---

## 六、诚实说明与已知边界

### 已验证

- 14 条单测（含 2 条在 Save 层）+ 3 组反向验证
- 端到端：小图不碰、合成大图缩小、照片大图兜底转 JPEG 并降 47%
- 迁移 14 已应用
- 全量回归

### 未验证 / 已知边界

1. **没有用真实照片验证过**。测试图都是程序生成的（渐变/噪声）。
   ~~**EXIF 方向标记没处理**~~ ✅ **已修复**（2026-12-24，见
   `exif-orientation-delivery.md`）。8 种方向都转正，大小端 EXIF 都测了。

2. **WebP 缩放没有测试覆盖**。Go 标准库不能编码 WebP，
   代码路径是「解码 → 按 alpha 选 PNG/JPEG」，但**没有 WebP 测试样本**，
   这条分支实际没跑过。

3. **动画 GIF 完全不缩**。一个大体积动画 GIF 会原样存下来，
   也原样发给模型（模型只看第一帧，但我们要传整个文件）。
   更好的做法是「取第一帧转静态图再发」，但那会改变用户看到的附件内容。

4. **不上传原图**。缩放后原图就丢了，用户拿不回原始分辨率。
   要保留的话应该「存原图 + 另存缩略版」，代价是磁盘翻倍。
   当前选择是不留——附件是给模型看的，不是给用户存档的。

5. **缩略图本身没生成**。列表/气泡里用的是「缩放后的图」当预览，
   不是独立的缩略图。一张 1568px 的 JPEG 约 900KB，
   滚动历史消息时仍要解码这么多——真正该做的是另存一份 200px 缩略图。

6. **没有并发压缩的上限**。多个大图同时上传会并发跑压缩，
   每个都要解码 + CatmullRom + 编码，CPU 会短时打满。没有限流。

7. **只测了 SQLite**。PostgreSQL 未测（与缩放无关，但按惯例记录）。

8. **`golang.org/x/image` 是新增依赖**。
   我特意锁在 v0.24.0 以保持 `go 1.23`——如果将来升级到 `@latest`，
   它会把 `go.mod` 推到 1.26，需要同步更新 Dockerfile。

---

## 七、相关文档

- `attachment-vision-delivery.md` —— 附件功能本身（本轮补的是它的边界 4）
- `backup-includes-attachments-delivery.md` —— 附件纳入备份
- `api-contract.md` —— 第 8.5 节「附件」
- `database.md` —— 迁移 14
