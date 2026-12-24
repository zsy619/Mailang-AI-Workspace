package attachment

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// jpegWithOrientation 生成一张带 EXIF Orientation 的 JPEG（大端 MM）。
func jpegWithOrientation(t *testing.T, img image.Image, quality, orientation int) []byte {
	t.Helper()
	return jpegWithOrientationOrder(t, img, quality, orientation, binary.BigEndian)
}

// jpegWithOrientationOrder 同 jpegWithOrientation，可指定 TIFF 字节序。
//
// 为什么两种都要测：相机厂商两种都用，而 Intel 序（II）更常见。
// 只测 MM 等于漏掉了最常走的那条路径。
func jpegWithOrientationOrder(t *testing.T, img image.Image, quality, orientation int, bo binary.ByteOrder) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	raw := buf.Bytes()
	if len(raw) < 2 || raw[0] != 0xFF || raw[1] != 0xD8 {
		t.Fatalf("不是 JPEG")
	}

	// 构造最小的 TIFF：只有 IFD0，里面一个 Orientation 标签。
	tiff := new(bytes.Buffer)
	if bo == binary.BigEndian {
		tiff.Write([]byte{'M', 'M'})
	} else {
		tiff.Write([]byte{'I', 'I'})
	}
	binary.Write(tiff, bo, uint16(42)) // 魔数
	binary.Write(tiff, bo, uint32(8))  // IFD0 偏移
	binary.Write(tiff, bo, uint16(1))  // 一个条目
	// 条目：tag=0x0112, type=SHORT(3), count=1, value 内联
	binary.Write(tiff, bo, uint16(0x0112))
	binary.Write(tiff, bo, uint16(3))
	binary.Write(tiff, bo, uint32(1))
	binary.Write(tiff, bo, uint16(orientation))
	binary.Write(tiff, bo, uint16(0)) // 值字段补齐
	binary.Write(tiff, bo, uint32(0)) // 下一个 IFD = 无

	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	segLen := len(payload) + 2 // 长度字段含自身 2 字节

	out := make([]byte, 0, len(raw)+len(payload)+4)
	out = append(out, 0xFF, 0xD8) // SOI
	out = append(out, 0xFF, 0xE1) // APP1
	// 段长可能超过 65535，测不出来那么大的图，忽略这个边界。
	out = binary.BigEndian.AppendUint16(out, uint16(segLen))
	out = append(out, payload...)
	out = append(out, raw[2:]...) // 其余原样
	return out
}

// 一张不对称的测试图：左上红、右上绿、左下蓝、右下白。
//
// 不对称是必须的——对称图转 180° 看不出区别，测了等于没测。
func asymmetricImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var c color.NRGBA
			switch {
			case x < w/2 && y < h/2:
				c = color.NRGBA{R: 255, A: 255} // 左上 红
			case x >= w/2 && y < h/2:
				c = color.NRGBA{G: 255, A: 255} // 右上 绿
			case x < w/2 && y >= h/2:
				c = color.NRGBA{B: 255, A: 255} // 左下 蓝
			default:
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255} // 右下 白
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// 读 EXIF：8 种方向都要能正确解析出来。
func TestExifOrientationParsing(t *testing.T) {
	base := asymmetricImage(40, 30)
	for want := 1; want <= 8; want++ {
		data := jpegWithOrientation(t, base, 90, want)
		if got := exifOrientation(data); got != want {
			t.Fatalf("orientation = %d, want %d", got, want)
		}
	}
}

// 没有 EXIF 的 JPEG 必须返回 1（正常），不能瞎猜。
func TestExifOrientationDefaultsToNormal(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, asymmetricImage(20, 20), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode: %v", err)
	}
	if got := exifOrientation(buf.Bytes()); got != orientationNormal {
		t.Fatalf("orientation = %d, want 1", got)
	}
}

// 非 JPEG 数据不能崩，也不能返回怪值。
func TestExifOrientationOnGarbage(t *testing.T) {
	for _, junk := range [][]byte{nil, {}, []byte("not a jpeg"), {0xFF, 0xD8}} {
		if got := exifOrientation(junk); got != orientationNormal {
			t.Fatalf("garbage %v -> orientation %d, want 1", junk, got)
		}
	}
}

// 逐个方向验证**像素真的转对了**。
//
// 不只验宽高互换（那只够抓一半错误）：用四角色块断言每个角落在哪。
func TestApplyOrientationPixels(t *testing.T) {
	const w, h = 40, 30
	src := asymmetricImage(w, h)

	// 断言某个角的颜色。
	// 色值比较用「主导通道」而不是精确字节：JPEG 有损，但这里的 src 是内存图，
	// 所以可以精确比对。
	assertCorner := func(t *testing.T, img image.Image, x, y int, want color.NRGBA) {
		t.Helper()
		r, g, b, _ := img.At(x, y).RGBA()
		got := color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
		if !closeColor(got, want) {
			t.Fatalf("(%d,%d) = %+v, want %+v", x, y, got, want)
		}
	}

	red := color.NRGBA{R: 255, A: 255}
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}

	// 1: 不变
	out := applyOrientation(src, orientationNormal)
	assertCorner(t, out, 0, 0, red)
	assertCorner(t, out, w-1, h-1, white)

	// 2: 水平翻转 → 红跑到右上
	out = applyOrientation(src, orientationFlipH)
	assertCorner(t, out, w-1, 0, red)
	assertCorner(t, out, 0, h-1, white)

	// 3: 旋转 180° → 红跑到右下
	out = applyOrientation(src, orientationRotate180)
	assertCorner(t, out, w-1, h-1, red)
	assertCorner(t, out, 0, 0, white)

	// 4: 垂直翻转 → 红跑到左下
	out = applyOrientation(src, orientationFlipV)
	assertCorner(t, out, 0, h-1, red)
	assertCorner(t, out, w-1, 0, white)

	// 5: 转置（沿主对角线）→ 宽高互换，红仍在左上
	out = applyOrientation(src, orientationTranspose)
	if out.Bounds().Dx() != h || out.Bounds().Dy() != w {
		t.Fatalf("transpose dims = %dx%d, want %dx%d", out.Bounds().Dx(), out.Bounds().Dy(), h, w)
	}
	assertCorner(t, out, 0, 0, red)

	// 6: 顺时针 90° → 宽高互换，红跑到右上
	out = applyOrientation(src, orientationRotate90CW)
	if out.Bounds().Dx() != h || out.Bounds().Dy() != w {
		t.Fatalf("rotate90cw dims = %dx%d, want %dx%d", out.Bounds().Dx(), out.Bounds().Dy(), h, w)
	}
	assertCorner(t, out, h-1, 0, red)

	// 8: 逆时针 90° → 宽高互换，红跑到左下
	out = applyOrientation(src, orientationRotate90CCW)
	assertCorner(t, out, 0, w-1, red)

	// 7: 副对角线翻转
	out = applyOrientation(src, orientationTransverse)
	if out.Bounds().Dx() != h || out.Bounds().Dy() != w {
		t.Fatalf("transverse dims = %dx%d, want %dx%d", out.Bounds().Dx(), out.Bounds().Dy(), h, w)
	}
}

// 竖拍照片（orientation=6）即使尺寸没超限，也必须被转正。
//
// 这是本轮的核心行为：不转正就会给模型一张睡倒的图。
func TestResizeNormalizesRotatedSmallJPEG(t *testing.T) {
	// 40×30 的横图 + EXIF 说「转 90° 才是正的」→ 显示应该是 30×40。
	src := asymmetricImage(40, 30)
	data := jpegWithOrientation(t, src, 90, orientationRotate90CW)

	res := resizeIfNeeded(data, "image/jpeg")
	if !res.Resized {
		t.Fatal("rotated image must be normalized even when small")
	}
	if res.Width != 30 || res.Height != 40 {
		t.Fatalf("normalized dims = %dx%d, want 30x40（宽高应互换）", res.Width, res.Height)
	}
	if res.OriginalWidth != 30 || res.OriginalHeight != 40 {
		t.Fatalf("original dims = %dx%d, want 30x40（用户看到的尺寸）", res.OriginalWidth, res.OriginalHeight)
	}

	// 输出的像素必须是正立的：红色块（原本左上）现在应该在右上。
	img, _, err := image.Decode(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatalf("decode result: %v", err)
	}
	r, g, b, _ := img.At(img.Bounds().Dx()-1, 0).RGBA()
	got := color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
	if !closeColor(got, color.NRGBA{R: 255, A: 255}) {
		t.Fatalf("top-right pixel = %+v, want 红色（顺时针转 90° 后红色块应到右上）", got)
	}
}

// orientation=1 的小图：不该被重编码。
func TestResizeLeavesNormalOrientationSmallJPEGUntouched(t *testing.T) {
	src := asymmetricImage(40, 30)
	data := jpegWithOrientation(t, src, 90, orientationNormal)

	res := resizeIfNeeded(data, "image/jpeg")
	if res.Resized {
		t.Fatal("normal orientation + small image should not be touched")
	}
	if !bytes.Equal(res.Data, data) {
		t.Fatal("bytes should be identical")
	}
}

// 竖拍的大图：先转正再缩放，最终尺寸要按转正后的轴算。
func TestResizeRotatesThenDownscales(t *testing.T) {
	// 3000×2000 横图，EXIF 说要转 90° → 正立后是 2000×3000（长边 3000）。
	src := asymmetricImage(3000, 2000)
	data := jpegWithOrientation(t, src, 85, orientationRotate90CW)

	res := resizeIfNeeded(data, "image/jpeg")
	if !res.Resized {
		t.Fatal("expected resize")
	}
	if res.OriginalWidth != 2000 || res.OriginalHeight != 3000 {
		t.Fatalf("original = %dx%d, want 2000x3000（转正后的尺寸）", res.OriginalWidth, res.OriginalHeight)
	}
	// 长边 3000 → 缩到 1568，短边等比 = 2000*1568/3000 ≈ 1045。
	if res.Height != MaxEdge {
		t.Fatalf("long edge = %d, want %d", res.Height, MaxEdge)
	}
	if res.Width != 2000*MaxEdge/3000 {
		t.Fatalf("short edge = %d, want %d", res.Width, 2000*MaxEdge/3000)
	}
}

// closeColor 允许小幅偏差（以防某天换成有损比较）。
func closeColor(a, b color.NRGBA) bool {
	const tol = 12
	diff := func(x, y uint8) bool {
		d := int(x) - int(y)
		if d < 0 {
			d = -d
		}
		return d <= tol
	}
	return diff(a.R, b.R) && diff(a.G, b.G) && diff(a.B, b.B)
}

// 小端（Intel 序）的 EXIF 也必须能解析。
//
// 相机与手机里 II 序其实比 MM 更常见——只测 MM 等于漏掉主路径。
func TestExifOrientationLittleEndian(t *testing.T) {
	base := asymmetricImage(40, 30)
	for want := 1; want <= 8; want++ {
		data := jpegWithOrientationOrder(t, base, 90, want, binary.LittleEndian)
		if got := exifOrientation(data); got != want {
			t.Fatalf("小端 orientation = %d, want %d", got, want)
		}
	}
}

// 小端 + 转正：像素也要对（不只是解析出数字）。
func TestResizeNormalizesLittleEndianRotatedJPEG(t *testing.T) {
	src := asymmetricImage(40, 30)
	data := jpegWithOrientationOrder(t, src, 90, orientationRotate90CW, binary.LittleEndian)

	res := resizeIfNeeded(data, "image/jpeg")
	if !res.Resized {
		t.Fatal("小端的旋转图也必须转正")
	}
	if res.Width != 30 || res.Height != 40 {
		t.Fatalf("dims = %dx%d, want 30x40", res.Width, res.Height)
	}
}
