package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mailang/mailang-server/internal/platform/security"
)

// RestoreResult 是一次恢复的结果。
type RestoreResult struct {
	// Source 是备份文件路径。
	Source string `json:"source"`
	// Target 是解密后的明文数据库路径。
	Target string `json:"target"`
	// Encrypted 报告源备份是否已加密。
	Encrypted bool `json:"encrypted"`
	// SizeBytes 是解密后的大小。
	SizeBytes int64 `json:"size_bytes"`
	// Verified 报告完整性校验是否通过。
	Verified bool `json:"verified"`
	// Archived 报告源备份是不是「库 + 附件」的归档。
	Archived bool `json:"archived"`
	// RestoredUploads 是解出的附件文件数（纯库备份时为 0）。
	RestoredUploads int `json:"restored_uploads"`
}

// Restore 从备份文件恢复一份**明文**数据库到 target。
//
// 流程：
//  1. 判断源文件是不是加密备份（读 magic，不解密）
//  2. 加密的 → 解密到 target；明文的 → 直接复制到 target
//  3. 校验解密结果是不是一个有效的 SQLite 库
//
// **不覆盖正在使用的库**——target 由调用方指定。
// 覆盖线上库必须停服务（写库时替换文件会损坏数据），
// 那是运维脚本的事，不该由一个 HTTP 接口做。
//
// 加密备份解密需要口令：口令来自配置的 MAILANG_BACKUP_PASSPHRASE。
// 如果备份是用别的口令加密的，这个接口解不开——
// 那时应该用 scripts/restore.sh 手工指定口令。
func (b *Backuper) Restore(ctx context.Context, source, target string) (RestoreResult, error) {
	if strings.TrimSpace(source) == "" {
		return RestoreResult{}, fmt.Errorf("缺少备份文件路径")
	}
	if strings.TrimSpace(target) == "" {
		return RestoreResult{}, fmt.Errorf("缺少恢复目标路径")
	}
	if _, err := os.Stat(source); err != nil {
		return RestoreResult{}, fmt.Errorf("备份文件不存在: %w", err)
	}

	encrypted, err := security.IsEncryptedFile(source)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("读取备份文件头: %w", err)
	}

	res := RestoreResult{Source: source, Target: target, Encrypted: encrypted}

	// 第一步：拿到底层明文载荷（可能是 .db，也可能是 .tar.gz）。
	//
	// 加密的备份要先解密到临时文件——不能读进内存，
	// 归档里带着图片，几百 MB 很常见。
	payloadPath := source
	var tmpPayload string
	if encrypted {
		if b.cipher == nil {
			return RestoreResult{}, fmt.Errorf("备份是加密的，但服务未配置 MAILANG_BACKUP_PASSPHRASE；请用 scripts/restore.sh 手工恢复")
		}
		// 临时文件放在目标目录旁边，不用系统 /tmp：
		// 有些 Linux 的 /tmp 是 tmpfs（内存盘），几百 MB 的归档会直接吃满 RAM。
		tmpDir := filepath.Dir(target)
		if tmpDir == "" {
			tmpDir = "."
		}
		if err := os.MkdirAll(tmpDir, 0o755); err != nil {
			return RestoreResult{}, err
		}
		tmp, err := os.CreateTemp(tmpDir, ".mailang-restore-*.payload")
		if err != nil {
			return RestoreResult{}, fmt.Errorf("创建临时文件: %w", err)
		}
		tmpPayload = tmp.Name()
		tmp.Close()
		if err := b.cipher.DecryptFile(source, tmpPayload); err != nil {
			os.Remove(tmpPayload)
			return RestoreResult{}, fmt.Errorf("解密备份: %w", err)
		}
		payloadPath = tmpPayload
	}
	if tmpPayload != "" {
		defer os.Remove(tmpPayload)
	}

	// 第二步：按**内容**判断是不是归档（不看扩展名——扩展名可以随便改）。
	archived, err := isGzip(payloadPath)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("读取载荷格式: %w", err)
	}

	if archived {
		res.Archived = true
		// 归档里是「库 + uploads/」。uploads 解到配置的附件目录。
		n, err := extractArchive(payloadPath, target, b.uploadsDir)
		if err != nil {
			os.Remove(target)
			return RestoreResult{}, fmt.Errorf("解归档: %w", err)
		}
		res.RestoredUploads = n
	} else {
		// 老的纯库备份：直接落盘。
		data, err := os.ReadFile(payloadPath)
		if err != nil {
			return RestoreResult{}, fmt.Errorf("读备份载荷: %w", err)
		}
		if dir := filepath.Dir(target); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return RestoreResult{}, err
			}
		}
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return RestoreResult{}, fmt.Errorf("写恢复文件: %w", err)
		}
	}

	if st, err := os.Stat(target); err == nil {
		res.SizeBytes = st.Size()
	}

	// 校验：恢复出来的东西必须是个能用的库。
	// 「恢复成功」但文件是坏的，比恢复失败更糟糕。
	if err := verifySQLite(target); err != nil {
		os.Remove(target)
		return RestoreResult{}, fmt.Errorf("恢复的备份未通过完整性校验: %w", err)
	}
	res.Verified = true
	return res, nil
}

// List 列出备份目录里的备份文件（最新在前）。
//
// 同时标出每个文件是否已加密。
func (b *Backuper) List() ([]BackupInfo, error) {
	entries, err := os.ReadDir(b.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	out := make([]BackupInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !isBackupFileName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		item := BackupInfo{
			Path:      filepath.Join(b.dir, e.Name()),
			Name:      e.Name(),
			SizeBytes: info.Size(),
			ModTime:   info.ModTime().UTC().Format("2006-01-02T15:04:05Z"),
		}
		// 加密与否靠文件头判断，不靠扩展名（扩展名可以随便改）。
		if enc, err := security.IsEncryptedFile(item.Path); err == nil {
			item.Encrypted = enc
		}
		// 是不是归档也看内容（tar.gz 要跳过可能的加密头再看，这里只看扩展名
		// 就够——列表只用于展示，真正判定在 Restore 里按内容做）。
		item.Archived = strings.Contains(item.Name, ".tar.gz")
		// 有 sha256 校验文件就带上。
		if sum, err := os.ReadFile(item.Path + ".sha256"); err == nil {
			fields := strings.Fields(string(sum))
			if len(fields) > 0 {
				item.SHA256 = fields[0]
			}
		}
		out = append(out, item)
	}
	// 最新在前。
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// BackupInfo 是一个备份文件的信息。
type BackupInfo struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
	// Encrypted 报告这个备份是否已加密。
	Encrypted bool `json:"encrypted"`
	// SHA256 是校验和（如果有 .sha256 文件）。
	SHA256 string `json:"sha256,omitempty"`
	// Archived 报告这份备份是否包含附件目录（tar.gz）。
	Archived bool `json:"archived"`
}
