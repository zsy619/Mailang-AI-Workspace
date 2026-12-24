package attachment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mailang/mailang-server/pkg/apperr"
)

const (
	// MaxImageBytes 是单张图片的上限。
	//
	// 5MB 是权衡：足够手机直出的 JPEG，又不至于让请求体与模型请求失控。
	// 基座模型对图片有自己的大小限制，这里只挡住明显过大的。
	MaxImageBytes = 5 << 20

	// urlPrefix 是前端读取附件的路径前缀。
	urlPrefix = "/api/v1/attachments/"
)

// allowedMIME 是允许的图片类型。
//
// 白名单而不是黑名单：只接受浏览器能显示、模型能理解的三种位图。
// SVG 刻意不支持——它可以内嵌脚本，是个 XSS 面。
var allowedMIME = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

type Service struct {
	db *gorm.DB
	// dir 是附件落盘目录。
	dir string
}

func NewService(db *gorm.DB, dir string) *Service {
	return &Service{db: db, dir: dir}
}

// Dir 返回附件目录（供测试与文档使用）。
func (s *Service) Dir() string { return s.dir }

// Path 由 ID 与后缀推导落盘路径。
//
// 用两层子目录（前两位 / 次两位）分片：
// 单目录存几万个文件时，很多文件系统的 readdir 会明显变慢。
func (s *Service) Path(id, ext string) string {
	return PathFor(s.dir, id, ext)
}

// PathFor 由目录、ID、后缀推导落盘路径。
//
// 导出成纯函数是为了让清理任务也能算出文件位置，
// 而不必依赖一个 Service 实例（维护任务只需要路径，不需要数据库句柄）。
func PathFor(dir, id, ext string) string {
	if len(id) < 4 {
		return filepath.Join(dir, id+ext)
	}
	return filepath.Join(dir, id[:2], id[2:4], id+ext)
}

// Save 保存一份图片附件。
//
// 流程：限制大小 → 嗅探类型 → 白名单校验 → 读宽高 → 落盘 → 写元数据。
//
// 类型判定用 http.DetectContentType（读前 512 字节），**不信任客户端声明的
// Content-Type**：声明可以随便写，嗅探结果才是真的。
func (s *Service) Save(ctx context.Context, workspaceID, userID, filename string, r io.Reader) (DTO, error) {
	if strings.TrimSpace(workspaceID) == "" {
		return DTO{}, apperr.BadRequest("缺少工作空间")
	}

	// 多读 1 字节用来判断「是否超限」。
	limited := io.LimitReader(r, MaxImageBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return DTO{}, apperr.Wrap(err, "read upload")
	}
	if len(data) == 0 {
		return DTO{}, apperr.BadRequest("文件为空")
	}
	if len(data) > MaxImageBytes {
		return DTO{}, apperr.BadRequest(fmt.Sprintf("图片不能超过 %d MB", MaxImageBytes>>20))
	}

	mime := http.DetectContentType(data)
	// DetectContentType 对 webp 会返回 "image/webp"（Go 1.20+），
	// 但某些版本返回 application/octet-stream；做一次兜底判断。
	if mime == "application/octet-stream" && isWebP(data) {
		mime = "image/webp"
	}
	ext, ok := allowedMIME[mime]
	if !ok {
		return DTO{}, apperr.BadRequest("只支持 PNG / JPEG / GIF / WebP 图片")
	}

	// 缩放：只处理「确实超大」的图。小图原样保留，不重编码。
	//
	// 这一步必须在算 sha256 与落盘之前——存的是缩过的字节。
	rs := resizeIfNeeded(data, mime)
	data = rs.Data
	mime = rs.MIME
	if rs.Ext != "" {
		ext = rs.Ext
	}

	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	id := uuid.NewString()
	path := s.Path(id, ext)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return DTO{}, apperr.Wrap(err, "create upload dir")
	}
	// 先写临时文件再改名：中途失败不会留下半个文件。
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return DTO{}, apperr.Wrap(err, "write upload")
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return DTO{}, apperr.Wrap(err, "finalize upload")
	}

	row := &Attachment{
		ID:             id,
		WorkspaceID:    workspaceID,
		UserID:         userID,
		Filename:       sanitizeFilename(filename),
		MIME:           mime,
		SizeBytes:      int64(len(data)),
		SHA256:         digest,
		Width:          rs.Width,
		Height:         rs.Height,
		Resized:        rs.Resized,
		OriginalWidth:  rs.OriginalWidth,
		OriginalHeight: rs.OriginalHeight,
		Ext:            ext,
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		// 元数据写失败就把文件删掉，否则留下无人引用的孤儿文件。
		os.Remove(path)
		return DTO{}, apperr.Wrap(err, "save attachment")
	}
	return toDTO(row, urlPrefix), nil
}

// Get 取一条附件的元数据，并校验工作空间归属。
func (s *Service) Get(ctx context.Context, workspaceID, id string) (*Attachment, error) {
	var row Attachment
	if err := s.db.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("attachment not found")
		}
		return nil, apperr.Wrap(err, "load attachment")
	}
	if row.WorkspaceID != workspaceID {
		// 不泄露「这个 id 存在但属于别人」。
		return nil, apperr.NotFound("attachment not found")
	}
	return &row, nil
}

// Open 打开附件的文件句柄。调用方负责 Close。
func (s *Service) Open(ctx context.Context, workspaceID, id string) (*Attachment, *os.File, error) {
	row, err := s.Get(ctx, workspaceID, id)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(s.Path(row.ID, row.Ext))
	if err != nil {
		if os.IsNotExist(err) {
			// 元数据在但文件没了：数据不一致，按 404 处理比 500 更合适。
			return nil, nil, apperr.NotFound("attachment file missing")
		}
		return nil, nil, apperr.Wrap(err, "open attachment")
	}
	return row, f, nil
}

// ListByIDs 批量取附件（供组装多模态消息时用）。
//
// 顺序不保证——调用方按自己的 id 顺序重排。
func (s *Service) ListByIDs(ctx context.Context, workspaceID string, ids []string) (map[string]*Attachment, error) {
	out := make(map[string]*Attachment, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []Attachment
	if err := s.db.WithContext(ctx).
		Where("workspace_id = ? AND id IN ?", workspaceID, ids).
		Find(&rows).Error; err != nil {
		return nil, apperr.Wrap(err, "list attachments")
	}
	for i := range rows {
		out[rows[i].ID] = &rows[i]
	}
	return out, nil
}

// ReadBytes 读出一个附件的完整内容（组装模型请求时用）。
//
// 单独一个方法而不是让调用方 Open+ReadAll：这样「读不到就报什么错」
// 只有一处实现。
func (s *Service) ReadBytes(ctx context.Context, workspaceID, id string) ([]byte, *Attachment, error) {
	row, f, err := s.Open(ctx, workspaceID, id)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, apperr.Wrap(err, "read attachment")
	}
	return data, row, nil
}

// ReadAttachment 实现 chat 模块的 AttachmentReader：
// 返回 (内容, MIME, error)。
//
// 单独一个方法而不是让调用方拼 ReadBytes + 取 MIME：
// 接口应该是「调用方需要什么」而不是「我能提供什么」。
func (s *Service) ReadAttachment(ctx context.Context, workspaceID, id string) ([]byte, string, error) {
	data, row, err := s.ReadBytes(ctx, workspaceID, id)
	if err != nil {
		return nil, "", err
	}
	return data, row.MIME, nil
}

// URLPrefix 是前端访问附件的路径前缀。
func URLPrefix() string { return urlPrefix }

// URLFor 返回某个附件的访问地址。
func URLFor(id string) string { return urlPrefix + id }

// isWebP 判断是不是 WebP（RIFF....WEBP）。
func isWebP(data []byte) bool {
	return len(data) >= 12 &&
		string(data[0:4]) == "RIFF" &&
		string(data[8:12]) == "WEBP"
}

// sanitizeFilename 只保留用于展示的文件名，去掉路径分隔符与控制字符。
//
// 原始文件名永远不参与落盘路径推导（那里用 UUID），
// 但仍然要清洗：它会出现在响应头与前端展示里。
func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, string(os.PathSeparator), "_")
	if name == "" || name == "." || name == ".." {
		return "image"
	}
	// 限制长度，避免超长文件名撑爆 varchar(255)。
	if len([]rune(name)) > 120 {
		runes := []rune(name)
		name = string(runes[:120])
	}
	return name
}
