# EXIF 方向处理 · 交付说明

- **日期**：2026-12-24
- **对应缺口**：`image-resize-delivery.md` 边界 1「EXIF 方向标记没处理」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

上一轮我在边界里写了：

> **EXIF 方向标记没处理**：竖拍照片可能被当成横图缩放，
> 存下来是「转倒的」。这是个真实缺口。

### 为什么这是**正确性** bug，不是体验瑕疵

手机竖着拍照时，传感器记录的像素往往是**横的**，
然后在 EXIF 里写一个 `Orientation` 标签（1–8）告诉查看器「显示时请旋转/翻转」。

- **浏览器和系统相册会照做** → 用户在手机里看到的是正的
- **Go 的 `image/jpeg` 完全忽略 EXIF** → 我们解出来是传感器原始方向
- 于是我们把它缩放、存下来、编码成 base64 发给模型

**模型看到的是一张睡倒的照片，然后据此回答问题。**

用户完全不知道发生了什么——他上传时看到的是正的（本地预览），
之后消息里显示的是倒的，模型的回答也是基于倒着的图。

---

## 二、设计

### 2.1 只对 JPEG 解析

`Orientation` 出现在 JPEG 里的比例远高于 PNG/WebP/GIF
（手机与相机直出都是 JPEG）。为后三者写 TIFF 解析成本与收益不成比例。

### 2.2 读不到就当「正常」

没有 EXIF、格式不对、标签缺失、值不在 1–8 —— 一律返回 1。

**「不知道」就该按不处理算，不能猜。** 猜错的代价是「本来正的图被转歪」。

### 2.3 必须转正，即使不需要缩放

这是本轮最关键的一条：

```
一张 40×30 的小 JPEG，EXIF 说要转 90°
→ 尺寸完全在限制内，没有「缩放」的理由
→ 但**必须**转正，否则模型看到的是倒的
```

所以「需不需要处理」的判据从 2 条变成 3 条：

| 条件 | 动作 |
| --- | --- |
| 长边 > 1568 | 降分辨率 |
| 字节 > 1MB | 重编码（JPEG/WebP） |
| **Orientation != 1** | **转正像素**（PNG/JPEG 各自保持格式） |

### 2.4 先转正，再算长边

顺序很重要：转正会**交换宽高**（90°/270° 类变换）。

一张 3000×2000 的横图 + `Orientation=6` → 正立后是 **2000×3000**，
长边是 3000 而不是 3000（恰好相同，但如果原图是 2000×1500 就不同了）。

**先缩后转会把长边判据用错轴**——可能把一个 3000px 的图当成 2000px 放过。

所以流程是：解码 → 转正 → 用转正后的尺寸判长边 → 缩放。

### 2.5 转正用 q90 而不是 q85

转正是为了**修正错误**，不该顺手再降一档画质。
所以拆了 `encodeForQuality`：缩放路径用 85，转正路径用 90。

### 2.6 转正路径**不比较字节数**

「转正后文件变大」是可能发生的（原本是优化过的竖图）。
但「给模型一张睡倒的照片」比「多几十 KB」严重得多。

这里刻意不做「变大就不转」的优化——**正确性优先于体积**。
（对照：缩放路径也去掉了字节守卫，理由类似但更微妙，见 `image-resize-delivery.md`。）

### 2.7 手写 EXIF 解析，不加依赖

只需要的是一条链：

```
JPEG SOI → 遍历段落 → APP1 且以 "Exif\0\0" 开头 → TIFF 头
→ 字节序(II/MM) → 魔数 42 → IFD0 偏移 → 遍历 12 字节条目 → 找 tag 0x0112
```

约 100 行，覆盖了实际会遇到的 99% 情况。
用一个 EXIF 库会引入依赖（且多数库还会顺带解析一堆我们不需要的标签）。

### 2.8 8 种方向的像素映射

用**逐像素 switch** 而不是变换矩阵：

8 种方向里有一半是「翻转 + 旋转」的组合，
用矩阵表达反而更难读，而且**很容易把某个方向写反**
（反向验证时我确实把 6 写成了 8 的映射，测试立刻抓到了）。

---

## 三、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/attachment/exif.go` | **新增**：`exifOrientation`、`findExifTIFF`、`readOrientationTag`、`applyOrientation`（8 种） |
| `internal/modules/attachment/exif_test.go` | **新增**：7 条测试（含 8 方向逐像素断言） |
| `internal/modules/attachment/resize.go` | 读 EXIF、先转正后判长边、情况 C（只为转正）路径、`encodeForQuality` |

**没有数据库迁移**——转正是「存下来的字节不同」，字段没变。

---

## 四、验证

### 4.1 单元测试（9 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestExifOrientationParsing` | 8 种方向都能从真实 APP1 结构里解析出来 |
| `TestExifOrientationDefaultsToNormal` | 没有 EXIF 的 JPEG → 1 |
| `TestExifOrientationOnGarbage` | nil / 空 / 非 JPEG / 只有 SOI → 1，不崩 |
| `TestApplyOrientationPixels` | **8 种方向逐像素断言**（四角色块，不只验宽高互换） |
| `TestResizeNormalizesRotatedSmallJPEG` | 40×30 小图 + orientation=6 → **仍被转正**成 30×40，且红色块到右上 |
| `TestResizeLeavesNormalOrientationSmallJPEGUntouched` | orientation=1 的小图 → 字节完全不动 |
| `TestResizeRotatesThenDownscales` | 3000×2000 + orientation=6 → 原始记录为 2000×3000，长边缩到 1568 |
| `TestExifOrientationLittleEndian` | 小端（II）字节序的 8 个方向都能解析 |
| `TestResizeNormalizesLittleEndianRotatedJPEG` | 小端正转后像素也正确 |

**为什么逐像素而不只验宽高**：宽高互换只能抓到「方向 5–8 没做」这一半错误。
方向 2/3/4 不换宽高，只有像素能证明做对了。
`TestApplyOrientationPixels` 用四角色块（红左上/绿右上/蓝左下/白右下）断言每个角落在哪。

### 4.2 反向验证（2 组）

| 退回的改动 | 失败的测试 |
| --- | --- |
| 完全忽略 EXIF | `TestResizeNormalizesRotatedSmallJPEG`（`rotated image must be normalized even when small`）+ `TestResizeRotatesThenDownscales`（`original = 3000x2000, want 2000x3000`） |
| 把 6（顺时针）写成 8（逆时针）的映射 | `TestApplyOrientationPixels`（`(29,0) = 白, want 红`）+ `TestResizeNormalizesRotatedSmallJPEG`（`top-right pixel = 白, want 红色`） |

第二组值得说：我**真的**在写反向验证脚本时把这个方向写错了，
而测试立刻发现了——这说明「逐像素断言」不是多余的严格。

### 4.3 端到端

构造一张真实的带 EXIF 的 JPEG（像素 2000×1500，`Orientation=6` 顺时针 90°）：

```
上传 → resized: true
      original: 1500 x 2000     ← 转正后的尺寸（宽高互换）
      stored:   1176 x 1568     ← 长边 2000 缩到 1568，等比
      mime:     image/jpeg, 36045 字节
```

三个数字都对：宽高确实互换了，长边按转正后的 2000 算，
缩放比例 1568/2000 = 0.784 → 1500×0.784 = 1176。✅

### 4.4 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → 17 个包全绿
- 前端无改动（本轮纯后端）

---

## 五、诚实说明与已知边界

### 已验证

- 7 条单测（含 8 方向逐像素）
- 2 组反向验证（忽略 EXIF / 方向写反）
- 端到端：真实 EXIF JPEG 上传 → 尺寸互换 + 正确缩放
- 全量回归

### 未验证 / 已知边界

1. ~~**小端（II）字节序没测**~~ ✅ **写完文档就补上了**。
   `TestExifOrientationLittleEndian`（8 个方向）+ `TestResizeNormalizesLittleEndianRotatedJPEG`。
   两条都通过——解析器本来就同时支持 II/MM，只是之前没有测试证明。
   （这条本来是我在「已知边界」里坦白的缺口，写完立刻补了，比留着下轮好。）

2. **没测多段 EXIF / IFD1 / 缩略图**。
   有些 JPEG 有多个 APP1 段，或用 IFD1 存缩略图。
   我的解析取第一个含 "Exif\0\0" 的 APP1 的 IFD0——这在实际文件里通常够用，
   但没验证过复杂结构。

3. **没有用真实手机照片验证**。测试图都是程序生成的。
   真实照片可能有 EXIF 里其它标签、可能 Orientation 写在非常规位置。

4. **HEIC 不支持**。iPhone 默认拍 HEIC，我们连解码都不支持
   （`image` 包没这个格式）。上传会 400「只支持 PNG / JPEG / GIF / WebP」。
   这是已知限制，且比「静默出错」好。

5. **转正会重编码（有损）**。一次 q90 压缩。
   更优的做法是「只改 EXIF 标签、不动像素」——但**模型不读 EXIF**，
   所以必须动像素。这是无法避免的代价。

6. **PNG 带透明通道时转正会重编码 PNG**（无损，但体积可能变大）。
   当前不做体积优化（正确性优先），大 PNG 转正后体积可能增加几十 KB。

7. **没有处理 EXIF 的其它字段**（拍摄时间、GPS、相机型号）。
   这些标签会随重编码一起被丢弃——**对隐私其实是好事**
   （GPS 位置不会被带到模型那边），但这是我事后才想到的，
   不是刻意的隐私设计。

---

## 六、相关文档

- `image-resize-delivery.md` —— 缩放本身（本轮补的是它的边界 1）
- `attachment-vision-delivery.md` —— 附件功能
- `api-contract.md` —— 第 8.5 节「附件」
