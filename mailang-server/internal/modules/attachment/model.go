// Package attachment 管理用户上传的附件。
//
// 当前只支持图片：它是唯一会被送进模型的附件类型。
// 文档类附件需要先解析成文本（那是 RAG 的范畴），
// 不是「上传就能用」——所以刻意不做。
//
// ## 为什么文件不存数据库
//
// 聊天记录里的图片动辄几百 KB，存进 `ai_message_part.content` 会让
// 消息表膨胀、列表查询变慢。所以文件落在磁盘，数据库只存元数据。
//
// 代价是**备份要一起备**：只备份 .db 会丢掉图片。
// 这一点写在交付文档里，不藏着。
//
// ## 隔离
//
// 附件和 Bot / 会话一样按工作空间隔离。读取时校验 workspace_id，
// 跨空间访问一律 404——与其余资源保持一致。
package attachment

import (
	"time"
)

// Attachment 是一条附件元数据。
//
// 文件本体在磁盘上，路径由 ID 推导（见 Service.Path），
// 不在数据库里存可变的绝对路径——换部署目录时不该需要改数据。
type Attachment struct {
	ID          string `gorm:"type:varchar(36);primaryKey"`
	WorkspaceID string `gorm:"type:varchar(36);index"`
	UserID      string `gorm:"type:varchar(36);index"`
	// Filename 是用户上传时的原始文件名，仅用于展示与下载。
	Filename string `gorm:"type:varchar(255)"`
	// MIME 是服务端**嗅探**出来的类型，不信任客户端声明。
	MIME string `gorm:"type:varchar(64)"`
	// SizeBytes 是实际写入的字节数。
	SizeBytes int64
	// SHA256 便于去重与完整性核对。
	SHA256 string `gorm:"type:varchar(64);index"`
	// Width / Height 只对图片有意义；解码失败时为 0。
	Width  int
	Height int
	// Ext 是落盘文件的后缀（由 MIME 推导，不信任原始文件名）。
	Ext string `gorm:"type:varchar(8)"`
	// Resized 报告服务端是否做过缩放（原图超长边或超大字节）。
	Resized bool `gorm:"default:false"`
	// OriginalWidth / OriginalHeight 是上传时的原始尺寸。
	// 没缩放过时与 Width/Height 相同。
	OriginalWidth  int       `gorm:"default:0"`
	OriginalHeight int       `gorm:"default:0"`
	CreatedAt      time.Time `gorm:"autoCreateTime"`
}

func (Attachment) TableName() string { return "ai_attachment" }

// DTO 是对外暴露的附件信息。
type DTO struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	MIME      string `json:"mime"`
	SizeBytes int64  `json:"size_bytes"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	// Resized 为真表示服务端缩放过（超长边或超大体积）。
	Resized bool `json:"resized"`
	// OriginalWidth / OriginalHeight 是上传时的原始尺寸，便于展示「已压缩」。
	OriginalWidth  int `json:"original_width"`
	OriginalHeight int `json:"original_height"`
	// URL 是可直接用于 <img src> 的地址。
	URL string `json:"url"`
	// SHA256 便于前端判断重复上传。
	SHA256    string `json:"sha256"`
	CreatedAt string `json:"created_at"`
}

func toDTO(a *Attachment, urlPrefix string) DTO {
	return DTO{
		ID:             a.ID,
		Filename:       a.Filename,
		MIME:           a.MIME,
		SizeBytes:      a.SizeBytes,
		Width:          a.Width,
		Height:         a.Height,
		Resized:        a.Resized,
		OriginalWidth:  a.OriginalWidth,
		OriginalHeight: a.OriginalHeight,
		URL:            urlPrefix + a.ID,
		SHA256:         a.SHA256,
		CreatedAt:      a.CreatedAt.UTC().Format(time.RFC3339),
	}
}
