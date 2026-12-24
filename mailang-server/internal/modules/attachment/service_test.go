package attachment

import (
	"bytes"
	"context"
	"errors"
	"github.com/mailang/mailang-server/internal/platform/dbtime"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/mailang/mailang-server/pkg/apperr"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/a.db"), &gorm.Config{
		NowFunc: dbtime.Now,
		Logger:  logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&Attachment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// pngBytes 生成一张 w×h 的纯色 PNG。
func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func statusOf(err error) int {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

// 正常上传：落盘、元数据正确、能读回来。
func TestSaveAndRead(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	svc := NewService(db, dir)
	ctx := context.Background()

	data := pngBytes(t, 40, 30)
	dto, err := svc.Save(ctx, "ws-a", "user-1", "测试图.png", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if dto.MIME != "image/png" {
		t.Fatalf("mime = %q", dto.MIME)
	}
	if dto.Width != 40 || dto.Height != 30 {
		t.Fatalf("dimensions = %dx%d, want 40x30", dto.Width, dto.Height)
	}
	if dto.SizeBytes != int64(len(data)) {
		t.Fatalf("size = %d, want %d", dto.SizeBytes, len(data))
	}

	// 文件真的在磁盘上，且字节一致。
	row, f, err := svc.Open(ctx, "ws-a", dto.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()
	onDisk, err := os.ReadFile(svc.Path(row.ID, row.Ext))
	if err != nil {
		t.Fatalf("read disk: %v", err)
	}
	if !bytes.Equal(onDisk, data) {
		t.Fatal("on-disk bytes differ from uploaded bytes")
	}
}

// 上传超长边的图时，Save 必须存**缩过**的版本。
//
// 这测的是「缩放真的接进了上传链路」，而不只是 resizeIfNeeded 本身对。
func TestSaveDownscalesOversizedImage(t *testing.T) {
	svc := NewService(testDB(t), t.TempDir())
	ctx := context.Background()

	// 3000×2000 超过 MaxEdge。
	data := makePNG(t, 3000, 2000)
	dto, err := svc.Save(ctx, "ws-a", "u", "big.png", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !dto.Resized {
		t.Fatal("should report resized")
	}
	if dto.OriginalWidth != 3000 || dto.OriginalHeight != 2000 {
		t.Fatalf("original = %dx%d, want 3000x2000", dto.OriginalWidth, dto.OriginalHeight)
	}
	if dto.Width != 1568 {
		t.Fatalf("stored width = %d, want 1568", dto.Width)
	}
	if dto.SizeBytes >= int64(len(data)) {
		// 真实照片一定会变小；合成图不一定，但至少要「存下来的是缩过的」。
		t.Logf("注意：%d -> %d 字节（合成图可能变大）", len(data), dto.SizeBytes)
	}

	// 磁盘上的文件必须就是缩过的那份。
	row, f, err := svc.Open(ctx, "ws-a", dto.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()
	onDisk, _ := os.ReadFile(svc.Path(row.ID, row.Ext))
	cfg, _, err := image.DecodeConfig(bytes.NewReader(onDisk))
	if err != nil {
		t.Fatalf("on-disk image not decodable: %v", err)
	}
	if cfg.Width != 1568 {
		t.Fatalf("on-disk width = %d, want 1568 (应该是缩过的版本)", cfg.Width)
	}
}

// 小图上传：不缩，也不标记 Resized。
func TestSaveKeepsSmallImage(t *testing.T) {
	svc := NewService(testDB(t), t.TempDir())
	dto, err := svc.Save(context.Background(), "ws-a", "u", "s.png", bytes.NewReader(pngBytes(t, 60, 60)))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if dto.Resized {
		t.Fatal("small image should not be resized")
	}
	if dto.Width != 60 || dto.Height != 60 {
		t.Fatalf("dims = %dx%d", dto.Width, dto.Height)
	}
}

// MIME 必须靠嗅探，不能信任客户端声明。
func TestMIMESniffedNotTrusted(t *testing.T) {
	db := testDB(t)
	svc := NewService(db, t.TempDir())
	ctx := context.Background()

	// 文件名声称是 png，内容是纯文本 → 必须被拒。
	_, err := svc.Save(ctx, "ws-a", "u", "evil.png", bytes.NewReader([]byte("这不是图片")))
	if statusOf(err) != 400 {
		t.Fatalf("expected 400 for non-image, got %v", err)
	}
}

// 超限必须被拒，且不能把超限内容写进磁盘。
func TestRejectsOversizedUpload(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	svc := NewService(db, dir)
	ctx := context.Background()

	// 构造一个「合法的 PNG 头 + 大量填充」的超限文件。
	header := pngBytes(t, 2, 2)
	big := make([]byte, MaxImageBytes+1024)
	copy(big, header)

	_, err := svc.Save(ctx, "ws-a", "u", "big.png", bytes.NewReader(big))
	if statusOf(err) != 400 {
		t.Fatalf("expected 400 for oversized, got %v", err)
	}
	// 不应该留下任何文件。
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		t.Fatalf("oversized upload left a file: %s", e.Name())
	}
}

// 空文件必须被拒。
func TestRejectsEmptyUpload(t *testing.T) {
	svc := NewService(testDB(t), t.TempDir())
	if _, err := svc.Save(context.Background(), "ws-a", "u", "x.png", bytes.NewReader(nil)); statusOf(err) != 400 {
		t.Fatalf("expected 400 for empty, got %v", err)
	}
}

// 跨空间访问一律 404（不泄露存在性）。
func TestWorkspaceIsolation(t *testing.T) {
	svc := NewService(testDB(t), t.TempDir())
	ctx := context.Background()

	dto, err := svc.Save(ctx, "ws-a", "u", "x.png", bytes.NewReader(pngBytes(t, 5, 5)))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := svc.Get(ctx, "ws-b", dto.ID); statusOf(err) != 404 {
		t.Fatalf("cross-workspace Get should 404, got %v", err)
	}
	if _, _, err := svc.Open(ctx, "ws-b", dto.ID); statusOf(err) != 404 {
		t.Fatalf("cross-workspace Open should 404, got %v", err)
	}
	if _, _, err := svc.ReadAttachment(ctx, "ws-b", dto.ID); statusOf(err) != 404 {
		t.Fatalf("cross-workspace ReadAttachment should 404, got %v", err)
	}
}

// 文件被删但元数据还在 → 404 而不是 500。
func TestMissingFileIsNotFound(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	svc := NewService(db, dir)
	ctx := context.Background()

	dto, err := svc.Save(ctx, "ws-a", "u", "x.png", bytes.NewReader(pngBytes(t, 5, 5)))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	row, err := svc.Get(ctx, "ws-a", dto.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if err := os.Remove(svc.Path(row.ID, row.Ext)); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, _, err := svc.Open(ctx, "ws-a", dto.ID); statusOf(err) != 404 {
		t.Fatalf("missing file should 404, got %v", err)
	}
}

// 文件名要清洗：路径分隔符不能进库。
func TestFilenameSanitized(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd": "passwd",
		"/abs/path.png":    "path.png",
		"":                 "image",
		"..":               "image",
	}
	for in, want := range cases {
		if got := sanitizeFilename(in); got != want {
			t.Fatalf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

// 落盘路径必须分片，避免单目录堆几万个文件。
func TestPathIsSharded(t *testing.T) {
	svc := NewService(testDB(t), "/base")
	p := svc.Path("abcdef123456", ".png")
	want := filepath.Join("/base", "ab", "cd", "abcdef123456.png")
	if p != want {
		t.Fatalf("path = %q, want %q", p, want)
	}
}

// 批量取：只返回本空间的，且按 id 聚合。
func TestListByIDsScoped(t *testing.T) {
	db := testDB(t)
	svc := NewService(db, t.TempDir())
	ctx := context.Background()

	a, _ := svc.Save(ctx, "ws-a", "u", "a.png", bytes.NewReader(pngBytes(t, 3, 3)))
	b, _ := svc.Save(ctx, "ws-b", "u", "b.png", bytes.NewReader(pngBytes(t, 3, 3)))

	got, err := svc.ListByIDs(ctx, "ws-a", []string{a.ID, b.ID})
	if err != nil {
		t.Fatalf("ListByIDs: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected only ws-a's attachment, got %d", len(got))
	}
	if _, ok := got[a.ID]; !ok {
		t.Fatal("ws-a attachment missing")
	}
}
