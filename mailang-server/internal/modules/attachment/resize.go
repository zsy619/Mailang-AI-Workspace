package attachment

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	// WebP 解码：标准库没有，靠 x/image。
	_ "golang.org/x/image/webp"

	xdraw "golang.org/x/image/draw"
)

const (
	// MaxEdge 是缩放后长边的上限（像素）。
	MaxEdge = 1568

	// MaxBytes 是「不缩也发得动」的阈值。
	//
	// 长边没超但体积超了也要缩：模型侧看分辨率，
	// 但网络与内存看的是字节数。
	MaxBytes = 1 << 20 // 1MB

	// jpegQuality 是重编码 JPEG 的质量。
	//
	// 85 是常见折中：多数图与 95 肉眼无差，体积小 40% 左右。
	jpegQuality = 85
)

// resizeResult 是缩放的结果。
type resizeResult struct {
	Data   []byte
	MIME   string
	Ext    string
	Width  int
	Height int
	// Resized 报告是否真的重编码过。
	Resized bool
	// 原尺寸，便于 UI 显示「已从 4000×3000 压缩」。
	OriginalWidth  int
	OriginalHeight int
}

// resizeIfNeeded 判断是否需要缩放，需要则做。
//
// 不需要缩放时**把原始数据原样返回**（不重编码）。
func resizeIfNeeded(data []byte, mime string) resizeResult {
	res := resizeResult{MIME: mime, Data: data, Ext: allowedMIME[mime]}

	// 先读尺寸。解不出来就原样返回——缩不了总比阻断上传强。
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		// 类型已经被上传接口拦过，走到这里通常是少见的编码变体。
		return res
	}
	res.Width, res.Height = cfg.Width, cfg.Height
	res.OriginalWidth, res.OriginalHeight = cfg.Width, cfg.Height

	// EXIF 方向：只对 JPEG 解析。
	//
	// 手机竖拍时像素是横的，靠 EXIF 说「显示时转 90°」。
	// Go 的解码器不看 EXIF，所以要自己转正——
	// 否则发给模型的是一张睡倒的照片，模型据此作答就是错的。
	orientation := orientationNormal
	if mime == "image/jpeg" {
		orientation = exifOrientation(data)
	}
	needsRotation := orientation != orientationNormal

	dimsOversized := cfg.Width > MaxEdge || cfg.Height > MaxEdge
	bytesOversized := len(data) > MaxBytes

	// 三件事都不需要做：原样返回（连解码都省了）。
	if !dimsOversized && !bytesOversized && !needsRotation {
		return res
	}

	// 动画 GIF 不能缩：缩完只剩第一帧，那是内容损失。
	if format == "gif" && isAnimatedGIF(data) {
		return res
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return res
	}

	// 先转正，再考虑缩放。
	//
	// 顺序很重要：转正会交换宽高（90°/270° 类），
	// 先缩后转会把长边判据用错轴。
	if needsRotation {
		src = applyOrientation(src, orientation)
		b := src.Bounds()
		// 转正后的尺寸才是「用户看到的尺寸」，用它做后续判据与展示。
		res.Width, res.Height = b.Dx(), b.Dy()
		res.OriginalWidth, res.OriginalHeight = b.Dx(), b.Dy()
		dimsOversized = b.Dx() > MaxEdge || b.Dy() > MaxEdge
	}

	// 情况 A：像素太多 → 降分辨率。
	//
	// 这是主要收益路径：省 token、省带宽、避免撞供应商上限。
	if dimsOversized {
		b := src.Bounds()
		targetW, targetH := fitWithin(b.Dx(), b.Dy(), MaxEdge)
		dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
		// CatmullRom 是高质量下采样：比 ApproxBiLinear 慢一点，
		// 但缩小时不会出现明显的摩尔纹。
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)

		outMIME, outExt, encoded, err := encodeFor(mime, dst)
		if err != nil {
			return res
		}

		// 兜底：按原格式编码后**还是太大**，且没有透明通道可丢，就改用 JPEG。
		//
		// 为什么需要这一步：照片存成 PNG 很常见（截图工具、macOS 截屏都这样），
		// 而 PNG 对照片的压缩率极差——实测一张 1.7MB 的 3000×2000 图，
		// 缩到 1568 后按 PNG 编码反而变成 3.0MB。
		// 「为了省 token 却把请求体撑大三倍」是不可接受的。
		//
		// 判定条件是「无 alpha」：没有透明通道就没有可丢的信息，
		// 只是从无损变有损（q85 肉眼看不出）。
		// 有 alpha 的图宁可大也不转——转了就丢透明，那是内容损失。
		if len(encoded) > MaxBytes && outMIME == "image/png" && !hasAlpha(dst) {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: jpegQuality}); err == nil && buf.Len() < len(encoded) {
				outMIME = "image/jpeg"
				outExt = ".jpg"
				encoded = buf.Bytes()
			}
		}
		// 注意：这里**不**比较字节数。
		//
		// 我第一版加了「缩完更大就不缩」的守卫，被测试打回来了：
		// 一张 1000×3000 的合成图缩到 522×1568 后字节反而多了 217
		// （原图的高频重复模式压缩率极高，缩完变平滑反而难压）。
		// 但**像素从 300 万降到 82 万**——而 token 成本跟像素走，不看字节。
		//
		// 所以「缩不缩」的判据是像素，不是体积。
		res.Data = encoded
		res.MIME = outMIME
		res.Ext = outExt
		res.Width = targetW
		res.Height = targetH
		res.Resized = true
		return res
	}

	// 情况 B：像素不多但字节很大（压缩很差的图）。
	//
	// **不能靠降分辨率解决**：像素本来就不多，再缩就是白白丢细节，
	// 模型能看的信息变少了——那不是优化，是降级。
	//
	// 能做的只有「重新压缩」：
	//   - JPEG / WebP：降质量能显著减体积，且只损失画质（像素不变）
	//   - PNG / GIF：重编码基本不减体积；转 JPEG 会丢透明通道与锐利边缘
	//                 → **原样保留**
	if bytesOversized && supportsLossyRecompress(mime) {
		for _, quality := range []int{jpegQuality, 75, 60} {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
				break
			}
			if buf.Len() < len(data) {
				res.Data = buf.Bytes()
				res.MIME = "image/jpeg"
				res.Ext = ".jpg"
				res.Resized = true
				return res
			}
		}
	}

	// 情况 C：只是为了转正（尺寸与体积都在限制内）。
	//
	// 这里**必须**重编码——转正本身就要改像素，没有「不重编码」的选项。
	// 代价是有了一次有损压缩；换来的是「模型看到的是正的」，
	// 这是正确性问题，不能用「省一次编码」去换。
	//
	// 用 encodeForQuality 而不是固定 JPEG：PNG 带透明通道时转 JPEG 会丢透明，
	// 那是内容损失，比「多几个字节」严重得多。
	if needsRotation {
		outMIME, outExt, encoded, err := encodeForQuality(mime, src, 90)
		if err != nil {
			return res
		}
		// **不比较字节数**：转正是必须的。
		res.Data = encoded
		res.MIME = outMIME
		res.Ext = outExt
		res.Resized = true
		return res
	}

	return res
}

// fitWithin 等比缩放到长边不超过 max。
func fitWithin(w, h, max int) (int, int) {
	if w <= max && h <= max {
		return w, h
	}
	if w >= h {
		nh := h * max / w
		// 极端长条图按比例会算出 0，至少留 1px。
		if nh < 1 {
			nh = 1
		}
		return max, nh
	}
	nw := w * max / h
	if nw < 1 {
		nw = 1
	}
	return nw, max
}

// encodeFor 按输入格式决定输出格式（默认质量）。
func encodeFor(inMIME string, img image.Image) (mime, ext string, data []byte, err error) {
	return encodeForQuality(inMIME, img, jpegQuality)
}

// encodeForQuality 同 encodeFor，但可指定 JPEG 质量。
//
// 转正（不是缩放）时用更高的质量：那一步的目的是修正方向，
// 不该顺手再降一档画质。
func encodeForQuality(inMIME string, img image.Image, quality int) (mime, ext string, data []byte, err error) {
	switch inMIME {
	case "image/png":
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return "", "", nil, err
		}
		return "image/png", ".png", buf.Bytes(), nil

	case "image/jpeg":
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return "", "", nil, err
		}
		return "image/jpeg", ".jpg", buf.Bytes(), nil

	case "image/webp":
		// Go 标准库不能编码 WebP。按有没有透明度二选一：
		// 有 alpha → PNG（保透明）；没有 → JPEG（照片体积小得多）。
		if hasAlpha(img) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return "", "", nil, err
			}
			return "image/png", ".png", buf.Bytes(), nil
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return "", "", nil, err
		}
		return "image/jpeg", ".jpg", buf.Bytes(), nil

	case "image/gif":
		// 单帧 GIF 转 PNG：GIF 只有 256 色，转 PNG 不损失。
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return "", "", nil, err
		}
		return "image/png", ".png", buf.Bytes(), nil
	}
	return "", "", nil, fmt.Errorf("不支持的图片类型：%s", inMIME)
}

// hasAlpha 判断图片是否有非完全不透明的像素。
//
// 抽样而不是全扫描：大图逐像素太慢，而透明区域几乎总是成片出现。
func hasAlpha(img image.Image) bool {
	b := img.Bounds()
	stepX := b.Dx() / 64
	if stepX < 1 {
		stepX = 1
	}
	stepY := b.Dy() / 64
	if stepY < 1 {
		stepY = 1
	}
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			_, _, _, a := img.At(x, y).RGBA()
			if a != 0xffff {
				return true
			}
		}
	}
	return false
}

// isAnimatedGIF 判断 GIF 是否有多帧。
func isAnimatedGIF(data []byte) bool {
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return false
	}
	return len(g.Image) > 1
}

// supportsLossyRecompress 判断这种格式能不能靠降质量减体积。
//
// PNG / GIF 是无损/索引色格式：重编码不减体积，转 JPEG 又会丢透明
// 与锐利边缘。这类图就算字节大也原样保留。
func supportsLossyRecompress(mime string) bool {
	return mime == "image/jpeg" || mime == "image/webp"
}
