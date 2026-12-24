package backup

// 备份归档：把数据库快照与附件目录打进同一个 tar.gz。
//
// ## 为什么必须一起备
//
// 附件（图片）不在数据库里——它落在 `MAILANG_UPLOAD_DIR` 下的磁盘文件，
// 数据库里只有元数据与消息里的附件 id。
//
// 只备份 `.db` 的后果：恢复之后所有历史图片都会 404。
// 消息里有 `part_type=image` 的 part，但对应文件不存在——
// 那是一种「看起来备份成功了、其实丢了一半数据」的状态。
//
// ## 格式选择
//
// tar.gz 而不是 zip：
//   - Go 标准库自带 `archive/tar` + `compress/gzip`，不引依赖
//   - 保留 Unix 权限信息（附件是 0600）
//   - 流式写入，不需要把整份数据读进内存
//
// ## 识别靠内容，不靠扩展名
//
// 恢复时先看 gzip 魔数（`1f 8b`）：
//   - 是 → 解归档
//   - 不是 → 当成老的纯 `.db` 备份处理
//
// 扩展名可以随便改，文件内容不能靠猜。这样老备份（`.db` / `.db.enc`）
// 仍然能被同一个恢复入口处理，不需要用户记住「哪个版本用哪种格式」。

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	// archiveDBName 是归档里数据库快照的成员名。
	archiveDBName = "mailang.db"
	// archiveUploadsPrefix 是归档里附件目录的前缀。
	archiveUploadsPrefix = "uploads/"
)

// isGzip 判断数据是不是 gzip 流。
func isGzip(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		// 太短：不可能是 gzip。
		return false, nil
	}
	return magic[0] == 0x1f && magic[1] == 0x8b, nil
}

// writeArchive 把数据库快照与附件目录打成 tar.gz。
//
// uploadsDir 为空或不存在时，只打数据库——这样「没配附件目录的部署」
// 仍然能正常备份，只是产物里没有 uploads/。
func writeArchive(dest, dbPath, uploadsDir string) error {
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			out.Close()
			os.Remove(dest)
		}
	}()

	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)

	// 1) 数据库。
	if err := addFileToTar(tw, dbPath, archiveDBName); err != nil {
		return fmt.Errorf("archive database: %w", err)
	}

	// 2) 附件（可选）。
	if uploadsDir != "" {
		if err := addDirToTar(tw, uploadsDir, archiveUploadsPrefix); err != nil {
			return fmt.Errorf("archive uploads: %w", err)
		}
	}

	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	committed = true
	return nil
}

// addFileToTar 往归档里加一个文件（用给定成员名）。
func addFileToTar(tw *tar.Writer, src, name string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Name:    name,
		Mode:    0o600,
		Size:    info.Size(),
		ModTime: info.ModTime(),
		// 固定的格式：换机器解包时行为一致。
		Format: tar.FormatPAX,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

// addDirToTar 递归把目录内容加进归档。
//
// 目录不存在时返回 nil（没有附件就是没有，不是错误）。
func addDirToTar(tw *tar.Writer, dir, prefix string) error {
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		// 归档内统一用正斜杠，跨平台可解。
		name := prefix + filepath.ToSlash(rel)
		return addFileToTar(tw, p, name)
	})
}

// extractArchive 解归档：数据库写到 dbDest，附件写到 uploadsDir。
//
// 返回解出的附件文件数。
//
// 路径安全：只接受以 "uploads/" 开头的成员，并且拒绝任何包含 ".." 的路径。
// 归档是**我们自己生成的**，但恢复时读的可能是别人给的备份文件——
// 不设防就变成任意文件写入。
func extractArchive(src, dbDest, uploadsDir string) (int, error) {
	f, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	uploads := 0

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return uploads, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}

		switch {
		case hdr.Name == archiveDBName:
			if err := os.MkdirAll(filepath.Dir(dbDest), 0o755); err != nil {
				return uploads, err
			}
			if err := writeFileFromTar(dbDest, hdr, tr); err != nil {
				return uploads, fmt.Errorf("extract database: %w", err)
			}

		case strings.HasPrefix(hdr.Name, archiveUploadsPrefix):
			if uploadsDir == "" {
				// 没配附件目录：跳过附件，只恢复数据库。
				continue
			}
			rel := strings.TrimPrefix(hdr.Name, archiveUploadsPrefix)
			if !safeRelPath(rel) {
				return uploads, fmt.Errorf("归档里有可疑路径，已拒绝：%q", hdr.Name)
			}
			dest := filepath.Join(uploadsDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return uploads, err
			}
			if err := writeFileFromTar(dest, hdr, tr); err != nil {
				return uploads, fmt.Errorf("extract upload: %w", err)
			}
			uploads++

		default:
			// 未知成员：忽略（向前兼容——将来加别的成员不该让老版本失败）。
			continue
		}
	}
	return uploads, nil
}

// writeFileFromTar 把当前成员写到 dest，权限固定 0600。
func writeFileFromTar(dest string, hdr *tar.Header, r io.Reader) error {
	// 先写临时文件再改名：解到一半失败不会留下半个数据库。
	tmp := dest + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			out.Close()
			os.Remove(tmp)
		}
	}()
	if _, err := io.Copy(out, r); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return err
	}
	committed = true
	return nil
}

// safeRelPath 判断归档里的相对路径是否安全。
//
// 拒绝：空、绝对路径、含 ".." 的路径段。
// 这是防「zip-slip」——恶意归档用 `../../etc/passwd` 就能写到任意位置。
func safeRelPath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return false
	}
	// path.Clean 会把 a/../../b 归一成 ../b，从而露出 ".."。
	cleaned := path.Clean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// errEmptyArchive 表示归档里没有数据库成员。
var errEmptyArchive = errors.New("归档里没有数据库快照")
