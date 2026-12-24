// Package security 的文件级加密。
//
// 为什么需要它：API Key 用 AES-GCM 加密是对的——它只在数据库里存密文。
// 但**备份文件**是整个数据库的副本，而数据库里**对话内容是明文**。
// 备份目录如果进了 git、被同步盘同步、或者随手发出去，
// 全部对话就出去了。
//
// 所以备份要单独加密一层。
//
// ## 为什么用 AES-GCM 而不是 AES-CTR + HMAC
//
// GCM 自带认证标签：密文被改动一个字节，解密就会失败。
// 这对备份特别重要——「坏备份比没备份更危险」，
// 因为它会让人误以为安全。CTR 模式没有这个性质。
//
// ## 分块流式
//
// 备份动辄几百 MB，一次读进内存不可接受，所以必须流式。
//
// GCM 的 Seal 要求 plaintext 全部在手，不能直接拿来做流式。
// 这里的做法是**分块独立加密**：
//
//	magic(8) | version(1) | prefix(8) | chunk*
//	chunk = plainLen(4) | ciphertext(plainLen + 16)
//	结尾用一个 plainLen=0 的块表示结束
//
// 每个块：
//   - nonce = prefix(8) ‖ counter(4)，counter 逐块递增
//   - AAD = counter，用来**防重排**（把第 3 块换到第 2 块的位置会认证失败）
//   - 独立的 GCM tag，块被改动一个字节就发现
//
// 结尾标记让**截断**也能被发现：少一块就读不到结尾，
// 读到损坏数据时报错而不是「成功」返回一个不完整的库。
package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// FileMagic 是加密备份文件的头。
	FileMagic = "MLBKv1\x00"
	// FileVersion 是格式版本。将来改格式时 +1。
	FileVersion byte = 1

	// headerLen = magic(8) + version(1) + prefix(8)
	headerLen = len(FileMagic) + 1 + 8
	// chunkSize 是每块明文的大小。
	//
	// 64KB 是权衡：太小则每块的开销（tag 16 字节）占比高，
	// 太大则内存占用高。64KB 对数据库文件很合适。
	chunkSize = 64 * 1024
	// fileExt 是加密备份文件使用的扩展名。
	fileExt = ".enc"
)

// ErrNotEncrypted 表示文件不是加密备份（头不对）。
var ErrNotEncrypted = errors.New("不是加密备份文件")

// FileCipher 用 AES-GCM 加密整个文件。
type FileCipher struct {
	aead cipher.AEAD
}

// NewFileCipher 从口令派生加密密钥。
//
// 口令用 SHA-256 派生 32 字节密钥：够用，且不引入额外依赖。
// 强度取决于口令本身——所以口令必须够长且随机
// （生产环境用 `openssl rand -hex 24`）。
//
// 口令为空时返回错误：**不提供「不加密」这个选项**。
// 想要明文备份是用户的自由，但那是另一条路径（比如手动 cp），
// 不该藏在默认路径里。
func NewFileCipher(passphrase string) (*FileCipher, error) {
	if strings.TrimSpace(passphrase) == "" {
		return nil, errors.New("备份加密口令不能为空")
	}
	sum := sha256.Sum256([]byte(passphrase))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &FileCipher{aead: aead}, nil
}

// EncryptFile 把 src 加密后写到 dst。
//
// 先写临时文件再原子改名：中途失败不会留下半个加密文件，
// 也不会覆盖掉已有的好备份。
func (c *FileCipher) EncryptFile(src, dst string) error {
	plain, err := os.Open(src)
	if err != nil {
		return err
	}
	defer plain.Close()

	if dir := filepath.Dir(dst); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mlbak-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// 任何失败路径都要清掉临时文件。
	committed := false
	defer func() {
		if !committed {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	prefix := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, prefix); err != nil {
		return err
	}
	if _, err := tmp.Write([]byte(FileMagic)); err != nil {
		return err
	}
	if _, err := tmp.Write([]byte{FileVersion}); err != nil {
		return err
	}
	if _, err := tmp.Write(prefix); err != nil {
		return err
	}

	counter := uint32(0)
	buf := make([]byte, chunkSize)
	for {
		n, readErr := io.ReadFull(plain, buf)
		if n > 0 {
			if err := c.writeChunk(tmp, prefix, counter, buf[:n]); err != nil {
				return err
			}
			counter++
		}
		if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	// 结尾标记：plainLen = 0。
	if err := c.writeChunk(tmp, prefix, counter, nil); err != nil {
		return err
	}

	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// 备份文件权限收紧：里面是全部对话。
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	committed = true
	return nil
}

// writeChunk 加密并写出一个块。
func (c *FileCipher) writeChunk(w io.Writer, prefix []byte, counter uint32, plain []byte) error {
	nonce := c.nonce(prefix, counter)
	aad := c.aad(counter)

	// Seal(dst, nonce, plaintext, aad)：plaintext 全部在手（≤64KB）。
	sealed := c.aead.Seal(nil, nonce, plain, aad)

	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(plain)))
	if _, err := w.Write(lenBuf[:]); err != nil {
		return err
	}
	_, err := w.Write(sealed)
	return err
}

// nonce 由文件前缀与块序号拼成。
//
// 前缀 8 字节随机 + 序号 4 字节 = 12 字节，正好是 GCM 的 nonce 长度。
// 同一文件内每个块的 nonce 唯一；不同文件靠前缀区分。
func (c *FileCipher) nonce(prefix []byte, counter uint32) []byte {
	out := make([]byte, c.aead.NonceSize())
	copy(out, prefix)
	binary.BigEndian.PutUint32(out[len(out)-4:], counter)
	return out
}

// aad 是每块的附加认证数据：块序号。
//
// 作用是**防重排**：把第 3 块搬到第 2 块的位置，
// 序号对不上，认证就会失败。
func (c *FileCipher) aad(counter uint32) []byte {
	out := make([]byte, 4)
	binary.BigEndian.PutUint32(out, counter)
	return out
}

// DecryptFile 解密 src 并写到 dst。
func (c *FileCipher) DecryptFile(src, dst string) error {
	plain, err := c.DecryptTo(src)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(dst); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(dst, plain, 0o600)
}

// DecryptTo 解密一个加密文件，返回明文内容。
//
// 整个文件读进内存——这是给「恢复」用的，不是热路径。
func (c *FileCipher) DecryptTo(src string) ([]byte, error) {
	raw, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	return c.Decrypt(raw)
}

// Decrypt 解密一段完整的加密文件内容。
func (c *FileCipher) Decrypt(raw []byte) ([]byte, error) {
	if len(raw) < headerLen {
		return nil, fmt.Errorf("%w：文件太短", ErrNotEncrypted)
	}
	if string(raw[:len(FileMagic)]) != FileMagic {
		return nil, ErrNotEncrypted
	}
	if raw[len(FileMagic)] != FileVersion {
		return nil, fmt.Errorf("不支持的备份格式版本：%d", raw[len(FileMagic)])
	}
	prefix := raw[len(FileMagic)+1 : headerLen]

	var out []byte
	counter := uint32(0)
	offset := headerLen
	for {
		if offset+4 > len(raw) {
			return nil, errors.New("加密备份被截断：读不到块长度")
		}
		plainLen := binary.BigEndian.Uint32(raw[offset : offset+4])
		offset += 4

		// 结尾标记：plainLen = 0。
		//
		// 但它的 **tag 必须验证**——否则砍掉结尾几字节也能「成功」读完，
		// 返回一份被截断的库而不报错。
		//
		// 这正是结尾标记存在的意义：它让「文件没被截断」变成一个**可验证的事实**，
		// 而不是「读完了就算完」。
		if plainLen == 0 {
			cipherLen := c.aead.Overhead()
			if offset+cipherLen > len(raw) {
				return nil, errors.New("加密备份被截断：缺少结尾标记")
			}
			// 结尾标记也要过认证：被改过就说明文件被动过。
			if _, err := c.aead.Open(nil, c.nonce(prefix, counter), raw[offset:offset+cipherLen], c.aad(counter)); err != nil {
				return nil, fmt.Errorf("结尾标记校验失败（文件被截断或已损坏）: %w", err)
			}
			return out, nil
		}
		// GCM tag 是 16 字节。
		cipherLen := int(plainLen) + c.aead.Overhead()
		if offset+cipherLen > len(raw) {
			return nil, errors.New("加密备份被截断：块数据不完整")
		}
		ciphertext := raw[offset : offset+cipherLen]
		offset += cipherLen

		plain, err := c.aead.Open(nil, c.nonce(prefix, counter), ciphertext, c.aad(counter))
		if err != nil {
			return nil, fmt.Errorf("解密失败（口令错误或文件已损坏，第 %d 块）: %w", counter, err)
		}
		out = append(out, plain...)
		counter++
	}
}

// IsEncryptedFile 判断路径指向的文件是不是加密备份。
//
// 读前 16 字节看 magic：不解密就能判断。
func IsEncryptedFile(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	header := make([]byte, len(FileMagic)+1)
	n, err := io.ReadFull(f, header)
	if err != nil && n < len(FileMagic) {
		// 文件比 magic 还短：不可能是加密备份。
		return false, nil
	}
	return string(header[:len(FileMagic)]) == FileMagic, nil
}

// EncryptedPath 给备份路径加上加密扩展名。
func EncryptedPath(path string) string {
	return strings.TrimSuffix(path, fileExt) + fileExt
}

// EncryptedExtension 是加密备份文件的扩展名。
func EncryptedExtension() string { return fileExt }
