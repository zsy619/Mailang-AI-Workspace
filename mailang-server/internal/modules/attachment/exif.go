package attachment

// EXIF 方向处理。
//
// ## 问题
//
// 手机竖着拍照时，传感器记录的像素往往是「横的」，然后在 EXIF 里写一个
// Orientation 标签（1–8）告诉查看器「显示时请旋转/翻转」。
//
// 浏览器与系统看图工具都会照做，所以用户在自己的相册里看到的是正的。
//
// 但 **Go 的 image/jpeg 完全忽略 EXIF**——解出来就是传感器原始方向。
// 我们把它缩放、存下来、编码成 base64 发给模型，
// 模型看到的是一张**睡倒的照片**，然后据它回答问题。
//
// 这是个正确性 bug，不是体验瑕疵：一张转倒的图会让视觉模型给出错误结论，
// 而且用户完全不知道发生了什么（他在界面上看到的是正的。
// 其实不对——我们存的也是倒的，所以界面上也显示倒的。
// 两种情况下都错，只是错法不同）。
//
// ## 做法
//
//   1. 只对 JPEG 解析 EXIF（Orientation 主要出现在 JPEG；
//      PNG/WebP/GIF 里极少，且解析成本与收益不成比例）
//   2. Orientation != 1 时，把像素**真正旋转/翻转**过来
//   3. 之后照常走缩放与编码
//
// 为什么不「保留原图 + 只改 EXIF 标签」：模型不读 EXIF，
// 必须把像素转正才有意义。

import (
	"encoding/binary"
	"image"
	"image/draw"
)

// 8 种 EXIF 方向（EXIF 2.3 规范）。
//
//	1 = 正常
//	2 = 水平翻转
//	3 = 旋转 180°
//	4 = 垂直翻转
//	5 = 沿主对角线翻转（转置）
//	6 = 顺时针旋转 90°
//	7 = 沿副对角线翻转
//	8 = 逆时针旋转 90°
const (
	orientationNormal      = 1
	orientationFlipH       = 2
	orientationRotate180   = 3
	orientationFlipV       = 4
	orientationTranspose   = 5
	orientationRotate90CW  = 6
	orientationTransverse  = 7
	orientationRotate90CCW = 8
)

// exifOrientation 从 JPEG 数据里读出 Orientation。
//
// 读不到（没有 EXIF、格式不对、标签缺失）都返回 1（正常）——
// 「不知道」就该按不处理算，不能猜。
func exifOrientation(data []byte) int {
	tiff, ok := findExifTIFF(data)
	if !ok {
		return orientationNormal
	}
	raw, ok := readOrientationTag(tiff)
	if !ok || raw < 1 || raw > 8 {
		return orientationNormal
	}
	return int(raw)
}

// findExifTIFF 在 JPEG 里找到 APP1(Exif) 段，返回其中 TIFF 头的起始位置。
//
// JPEG 结构：FFD8 之后是一串段落，每段以 FFxx + 2 字节长度 开头。
// 我们要找 FFE1（APP1）且内容以 "Exif\0\0" 开头的那一段。
func findExifTIFF(data []byte) ([]byte, bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, false
	}
	i := 2
	for i+4 <= len(data) {
		// 每个段落以 0xFF 开头；连续 0xFF 是填充字节。
		if data[i] != 0xFF {
			return nil, false
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return nil, false
		}
		marker := data[i]
		i++
		// 无长度的独立标记（RSTn / SOI / EOI）跳过。
		if marker == 0xD8 || marker == 0xD9 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		// 到了压缩数据（SOS）就说明图像数据开始，EXIF 一定在前面。
		if marker == 0xDA {
			return nil, false
		}
		if i+2 > len(data) {
			return nil, false
		}
		segLen := int(binary.BigEndian.Uint16(data[i : i+2]))
		if segLen < 2 || i+segLen > len(data) {
			return nil, false
		}
		payload := data[i+2 : i+segLen]
		if marker == 0xE1 && len(payload) > 6 && string(payload[:4]) == "Exif" && payload[4] == 0 && payload[5] == 0 {
			return payload[6:], true
		}
		i += segLen
	}
	return nil, false
}

// readOrientationTag 在 TIFF 结构里找 IFD0 的 Orientation 标签（0x0112）。
func readOrientationTag(tiff []byte) (uint16, bool) {
	if len(tiff) < 8 {
		return 0, false
	}
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return 0, false
	}
	// 42 是 TIFF 的魔数。
	if bo.Uint16(tiff[2:4]) != 42 {
		return 0, false
	}
	ifdOffset := int(bo.Uint32(tiff[4:8]))
	if ifdOffset < 8 || ifdOffset+2 > len(tiff) {
		return 0, false
	}
	count := int(bo.Uint16(tiff[ifdOffset : ifdOffset+2]))
	entryStart := ifdOffset + 2
	for e := 0; e < count; e++ {
		off := entryStart + e*12
		if off+12 > len(tiff) {
			return 0, false
		}
		tag := bo.Uint16(tiff[off : off+2])
		if tag != 0x0112 {
			continue
		}
		// Orientation 是 SHORT，值就内联在偏移字段的头 2 字节。
		return bo.Uint16(tiff[off+8 : off+10]), true
	}
	return 0, false
}

// applyOrientation 按 EXIF 方向把像素转正。
//
// orientation 为 1 时原样返回（不复制），避免无谓的内存开销。
func applyOrientation(src image.Image, orientation int) image.Image {
	if orientation == orientationNormal {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()

	// 5–8 会把宽高互换（90°/270° 类变换）。
	swap := orientation == orientationTranspose ||
		orientation == orientationRotate90CW ||
		orientation == orientationTransverse ||
		orientation == orientationRotate90CCW

	dw, dh := w, h
	if swap {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))

	// 逐像素映射。
	//
	// 用逐像素而不是 image/draw 的变换矩阵：8 种方向里有一半是「翻转 + 旋转」
	// 的组合，用矩阵表达反而更难读，且容易把某个方向写反。
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch orientation {
			case orientationFlipH: // 2: 水平翻转
				dx, dy = w-1-x, y
			case orientationRotate180: // 3: 旋转 180°
				dx, dy = w-1-x, h-1-y
			case orientationFlipV: // 4: 垂直翻转
				dx, dy = x, h-1-y
			case orientationTranspose: // 5: 沿主对角线翻转
				dx, dy = y, x
			case orientationRotate90CW: // 6: 顺时针 90°
				dx, dy = h-1-y, x
			case orientationTransverse: // 7: 沿副对角线翻转
				dx, dy = h-1-y, w-1-x
			case orientationRotate90CCW: // 8: 逆时针 90°
				dx, dy = y, w-1-x
			default:
				dx, dy = x, y
			}
			dst.Set(dx, dy, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// 确保 draw 包被引用：Set 的语义与 draw.Src 一致，
// 这里显式声明是为了让读者知道我们做的是「覆盖」而不是「混合」。
var _ = draw.Src
