package attachment

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// makePNG 生成一张 w×h 的渐变 PNG（比纯色更难压缩，更接近真实照片）。
func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{
				R: uint8(x % 256), G: uint8(y % 256), B: uint8((x + y) % 256), A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// makeJPEG 生成一张 w×h 的 JPEG。
func makeJPEG(t *testing.T, w, h int, quality int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{
				R: uint8(x % 256), G: uint8(y % 256), B: uint8((x * y) % 256), A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

// 超大图必须被缩到长边 1568，并标记 Resized。
func TestResizeDownscalesOversizedPNG(t *testing.T) {
	data := makePNG(t, 3000, 2000)
	before := len(data)

	res := resizeIfNeeded(data, "image/png")
	if !res.Resized {
		t.Fatalf("expected resize, got none (size %d)", before)
	}
	if res.OriginalWidth != 3000 || res.OriginalHeight != 2000 {
		t.Fatalf("original dims = %dx%d, want 3000x2000", res.OriginalWidth, res.OriginalHeight)
	}
	// 长边应正好是 MaxEdge。
	if res.Width != MaxEdge {
		t.Fatalf("long edge = %d, want %d", res.Width, MaxEdge)
	}
	// 等比：2000 * 1568/3000 ≈ 1045。
	wantH := 2000 * MaxEdge / 3000
	if res.Height != wantH {
		t.Fatalf("short edge = %d, want %d", res.Height, wantH)
	}

	// 缩完的图必须还能解码，且尺寸与记录一致。
	cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatalf("resized image is not decodable: %v", err)
	}
	if cfg.Width != res.Width || cfg.Height != res.Height {
		t.Fatalf("decoded %dx%d, recorded %dx%d", cfg.Width, cfg.Height, res.Width, res.Height)
	}
}

// 小图必须原样保留：字节完全一致，不重编码。
//
// 这条很关键——「什么都没做」也要花 CPU 重编码是最容易犯的过度优化。
func TestResizeKeepsSmallImageUntouched(t *testing.T) {
	data := makePNG(t, 60, 60)
	res := resizeIfNeeded(data, "image/png")

	if res.Resized {
		t.Fatal("small image should not be resized")
	}
	if !bytes.Equal(res.Data, data) {
		t.Fatal("small image bytes should be untouched")
	}
	if res.Width != 60 || res.Height != 60 {
		t.Fatalf("dims = %dx%d, want 60x60", res.Width, res.Height)
	}
	if res.MIME != "image/png" {
		t.Fatalf("mime = %q", res.MIME)
	}
}

// 长边没超、但字节超的 **PNG**：必须原样保留。
//
// 这一条是我第一版写错的地方，值得说清楚：
//
// 最初的想法是「体积超了就缩」，但尺寸本来就没超 MaxEdge，
// 缩完还是同样像素——白费 CPU，字节也没降（PNG 是噪声图，压不动）。
// 更糟的是「为了减体积而降分辨率」会**丢掉模型能看到的细节**，
// 那不是优化，是降级。
//
// 所以 PNG 这种情况正确做法是：不碰。
func TestResizeKeepsByteHeavyPNGUntouched(t *testing.T) {
	data := makeNoisyPNG(t, 1400, 1400)
	if len(data) <= MaxBytes {
		t.Fatalf("测试数据只有 %d 字节，构造不出「长边没超但体积超」的场景", len(data))
	}
	if 1400 > MaxEdge {
		t.Fatal("测试前提错了：长边不该超过 MaxEdge")
	}

	res := resizeIfNeeded(data, "image/png")
	if res.Resized {
		t.Fatalf("byte-heavy PNG must stay untouched (dims already within limits); resized to %dx%d",
			res.Width, res.Height)
	}
	if !bytes.Equal(res.Data, data) {
		t.Fatal("bytes should be untouched")
	}
}

// 长边没超、但字节超的 **JPEG**：靠降质量减体积，像素不变。
func TestResizeRecompressesByteHeavyJPEG(t *testing.T) {
	// 高质量 + 噪声 → 体积大但像素在限制内。
	data := makeNoisyJPEG(t, 1400, 1400, 100)
	if len(data) <= MaxBytes {
		t.Fatalf("测试数据只有 %d 字节，构造不出场景", len(data))
	}

	res := resizeIfNeeded(data, "image/jpeg")
	if !res.Resized {
		t.Fatalf("expected recompress (size %d)", len(data))
	}
	if len(res.Data) >= len(data) {
		t.Fatalf("recompressed should be smaller: %d -> %d", len(data), len(res.Data))
	}
	// **像素不变**——这是这条路径的关键：只降画质，不降分辨率。
	if res.Width != 1400 || res.Height != 1400 {
		t.Fatalf("dims must stay 1400x1400, got %dx%d", res.Width, res.Height)
	}
}

// JPEG 缩后仍然是 JPEG。
func TestResizeKeepsJPEGFormat(t *testing.T) {
	data := makeJPEG(t, 3000, 2000, 95)
	res := resizeIfNeeded(data, "image/jpeg")
	if !res.Resized {
		t.Fatal("expected resize")
	}
	if res.MIME != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", res.MIME)
	}
	if res.Ext != ".jpg" {
		t.Fatalf("ext = %q", res.Ext)
	}
	// 能按 JPEG 解出来。
	cfg, format, err := image.DecodeConfig(bytes.NewReader(res.Data))
	if err != nil || format != "jpeg" {
		t.Fatalf("not a jpeg: format=%q err=%v", format, err)
	}
	if cfg.Width != MaxEdge {
		t.Fatalf("width = %d", cfg.Width)
	}
}

// 竖图：高是长边，也要缩到 1568。
func TestResizePortraitOrientation(t *testing.T) {
	data := makePNG(t, 1000, 3000)
	res := resizeIfNeeded(data, "image/png")
	if !res.Resized {
		t.Fatal("expected resize")
	}
	if res.Height != MaxEdge {
		t.Fatalf("height = %d, want %d", res.Height, MaxEdge)
	}
	if res.Width != 1000*MaxEdge/3000 {
		t.Fatalf("width = %d", res.Width)
	}
}

// 动画 GIF 不缩：缩了只剩第一帧，是内容损失。
func TestResizeSkipsAnimatedGIF(t *testing.T) {
	// 造一个 3 帧的 GIF。
	var frames []*image.Paletted
	pal := color.Palette{color.Black, color.White}
	for i := 0; i < 3; i++ {
		img := image.NewPaletted(image.Rect(0, 0, 2000, 2000), pal)
		for x := 0; x < 2000; x++ {
			img.SetColorIndex(x, 0, uint8(i%2))
		}
		frames = append(frames, img)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: frames, Delay: []int{10, 10, 10}}); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	data := buf.Bytes()

	res := resizeIfNeeded(data, "image/gif")
	if res.Resized {
		t.Fatal("animated GIF must not be resized (would lose frames)")
	}
	if !bytes.Equal(res.Data, data) {
		t.Fatal("animated GIF bytes should be untouched")
	}
}

// fitWithin 的边界：极端长条图不能算出 0 像素。
func TestFitWithinEdgeCases(t *testing.T) {
	cases := []struct{ w, h, max, wantW, wantH int }{
		{100, 100, 1568, 100, 100},     // 不需要缩
		{3136, 100, 1568, 1568, 50},    // 横条
		{100, 3136, 1568, 50, 1568},    // 竖条
		{100000, 10, 1568, 1568, 1},    // 极端宽：高度至少 1
		{10, 100000, 1568, 1, 1568},    // 极端高：宽度至少 1
		{1568, 1000, 1568, 1568, 1000}, // 正好等于上限
	}
	for _, c := range cases {
		gotW, gotH := fitWithin(c.w, c.h, c.max)
		if gotW != c.wantW || gotH != c.wantH {
			t.Fatalf("fitWithin(%d,%d,%d) = %dx%d, want %dx%d",
				c.w, c.h, c.max, gotW, gotH, c.wantW, c.wantH)
		}
	}
}

// 有透明像素时要判为 alpha（决定 webp 转 PNG 还是 JPEG）。
func TestHasAlpha(t *testing.T) {
	opaque := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			opaque.Set(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	if hasAlpha(opaque) {
		t.Fatal("fully opaque image should report no alpha")
	}

	translucent := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 10; x++ {
			translucent.Set(x, y, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	translucent.Set(5, 5, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
	if !hasAlpha(translucent) {
		t.Fatal("image with a transparent pixel should report alpha")
	}
}

// 解不开的数据不能阻断上传：原样返回。
func TestResizeToleratesUndecodableData(t *testing.T) {
	junk := []byte("这不是图片")
	res := resizeIfNeeded(junk, "image/png")
	if res.Resized {
		t.Fatal("junk should not be resized")
	}
	if !bytes.Equal(res.Data, junk) {
		t.Fatal("junk should be returned as-is")
	}
}

// makeNoisyPNG 生成一张噪声 PNG（几乎无法压缩，用来可靠地超过字节阈值）。
func makeNoisyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// 简单的线性同余伪随机：确定性，不用 math/rand 的全局状态。
	seed := uint32(12345)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			img.Set(x, y, color.NRGBA{
				R: uint8(seed >> 24), G: uint8(seed >> 16), B: uint8(seed >> 8), A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode noisy png: %v", err)
	}
	return buf.Bytes()
}

// makeNoisyJPEG 生成噪声 JPEG（难压缩，便于构造大体积）。
func makeNoisyJPEG(t *testing.T, w, h, quality int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(999)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			img.Set(x, y, color.NRGBA{
				R: uint8(seed >> 24), G: uint8(seed >> 16), B: uint8(seed >> 8), A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("encode noisy jpeg: %v", err)
	}
	return buf.Bytes()
}

// 照片存成 PNG：缩完按 PNG 编码还是太大 → 应改用 JPEG。
//
// 这条是端到端实测逼出来的：一张 1.7MB 的 3000×2000 PNG
// 缩到 1568 后按 PNG 编码变成 3.0MB——「为了省 token 把请求体撑大三倍」
// 显然不可接受。
func TestResizeFallsBackToJPEGForHugePNG(t *testing.T) {
	data := makeNoisyPNG(t, 3000, 2000)
	if len(data) <= MaxBytes {
		t.Fatalf("测试数据太小（%d 字节）", len(data))
	}

	res := resizeIfNeeded(data, "image/png")
	if !res.Resized {
		t.Fatal("expected resize")
	}
	if res.Width != MaxEdge {
		t.Fatalf("width = %d, want %d", res.Width, MaxEdge)
	}
	// 关键：结果必须是 JPEG，且明显小于原图。
	if res.MIME != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg（PNG 编码太大应兜底转 JPEG）", res.MIME)
	}
	if len(res.Data) >= len(data) {
		t.Fatalf("fallback should shrink: %d -> %d", len(data), len(res.Data))
	}
}

// 有透明通道的 PNG：宁可大也不转 JPEG（转了会丢透明）。
func TestResizeKeepsTransparentPNGAsPNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3000, 2000))
	seed := uint32(4242)
	for y := 0; y < 2000; y++ {
		for x := 0; x < 3000; x++ {
			seed = seed*1664525 + 1013904223
			a := uint8(255)
			// 左半部分半透明。
			if x < 1500 {
				a = 128
			}
			img.Set(x, y, color.NRGBA{R: uint8(seed >> 24), G: uint8(seed >> 16), B: uint8(seed >> 8), A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	data := buf.Bytes()

	res := resizeIfNeeded(data, "image/png")
	if !res.Resized {
		t.Fatal("expected resize")
	}
	if res.MIME != "image/png" {
		t.Fatalf("mime = %q, want image/png（有透明通道不能转 JPEG）", res.MIME)
	}
}
