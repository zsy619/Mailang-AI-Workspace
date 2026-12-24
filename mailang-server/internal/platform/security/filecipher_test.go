package security

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPass = "test-backup-passphrase-123456"

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

// 加密再解密，内容必须完全一致。
func TestFileCipherRoundTrip(t *testing.T) {
	c, err := NewFileCipher(testPass)
	if err != nil {
		t.Fatalf("NewFileCipher: %v", err)
	}
	plain := []byte("麦浪 AI Workspace 的备份内容：全部对话 + API Key 密文")
	src := writeTemp(t, "plain.db", plain)
	dst := filepath.Join(t.TempDir(), "enc.db.enc")

	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	got, err := c.DecryptTo(dst)
	if err != nil {
		t.Fatalf("DecryptTo: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip mismatch:\n got %q\nwant %q", got, plain)
	}
}

// 加密后的文件里不能出现明文内容。
//
// 这是最关键的一条：加密了但明文还在，等于没加密。
func TestEncryptedFileDoesNotLeakPlaintext(t *testing.T) {
	c, err := NewFileCipher(testPass)
	if err != nil {
		t.Fatalf("NewFileCipher: %v", err)
	}
	secret := "这是一段不该出现在备份文件里的机密对话内容"
	src := writeTemp(t, "plain.db", []byte(secret))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")

	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if bytes.Contains(raw, []byte(secret)) {
		t.Fatal("plaintext leaked into encrypted file")
	}
	// 连部分内容都不能出现。
	if bytes.Contains(raw, []byte("机密对话")) {
		t.Fatal("partial plaintext leaked into encrypted file")
	}
}

// 口令错误必须失败，不能返回垃圾数据。
func TestDecryptWithWrongPassphraseFails(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "plain.db", []byte("内容"))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}

	wrong, _ := NewFileCipher("another-passphrase-abcdef")
	if _, err := wrong.DecryptTo(dst); err == nil {
		t.Fatal("decrypt with wrong passphrase must fail")
	}
}

// 密文被改动一个字节 → 解密必须失败。
//
// 这就是选 GCM 而不是 CTR 的理由：认证标签能发现篡改。
func TestTamperedCiphertextFails(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "plain.db", []byte(strings.Repeat("A", 100)))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// 改中间的一个字节。
	raw[len(raw)/2] ^= 0xFF
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := c.DecryptTo(dst); err == nil {
		t.Fatal("tampered ciphertext must fail to decrypt")
	}
}

// 截断必须被发现（不能返回「成功」但内容不全）。
func TestTruncatedFileFails(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "plain.db", []byte(strings.Repeat("B", 100000)))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	raw, _ := os.ReadFile(dst)
	// 砍掉尾部（丢掉了结尾标记）。
	if err := os.WriteFile(dst, raw[:len(raw)-10], 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := c.DecryptTo(dst); err == nil {
		t.Fatal("truncated file must fail")
	}
}

// 块重排必须被发现（AAD 里带了块序号）。
func TestReorderedChunksFail(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	// 造一份跨多个块的内容。
	src := writeTemp(t, "plain.db", []byte(strings.Repeat("C", 200000)))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	raw, _ := os.ReadFile(dst)

	// 找到第二块，把它的密文和第三块交换。
	header := len(FileMagic) + 1 + 8
	firstLen := int(raw[header])<<24 | int(raw[header+1])<<16 | int(raw[header+2])<<8 | int(raw[header+3])
	block1Start := header + 4
	block1Len := firstLen + 16
	block2Start := block1Start + block1Len
	secondLen := int(raw[block2Start])<<24 | int(raw[block2Start+1])<<16 | int(raw[block2Start+2])<<8 | int(raw[block2Start+3])
	block2Len := secondLen + 16
	block3Start := block2Start + 4 + block2Len

	// 交换第二、三块的密文（长度头保持原位，只换密文部分）。
	block2Cipher := raw[block2Start+4 : block2Start+4+secondLen+16]
	block3Cipher := raw[block3Start+4 : block3Start+4+int(raw[block3Start])<<24>>0]
	if len(block2Cipher) != len(block3Cipher) {
		// 长度不同就没法直接换，跳过这个用例。
		t.Skip("block sizes differ")
	}
	copy(raw[block2Start+4:], block3Cipher)
	copy(raw[block3Start+4:], block2Cipher)
	if err := os.WriteFile(dst, raw, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := c.DecryptTo(dst); err == nil {
		t.Fatal("reordered chunks must fail")
	}
}

// 空口令必须被拒绝：不提供「不加密」这个选项。
func TestEmptyPassphraseRejected(t *testing.T) {
	if _, err := NewFileCipher(""); err == nil {
		t.Fatal("empty passphrase must be rejected")
	}
	if _, err := NewFileCipher("   "); err == nil {
		t.Fatal("blank passphrase must be rejected")
	}
}

// 空文件也要能正常往返。
func TestEmptyFileRoundTrip(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "empty.db", nil)
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	got, err := c.DecryptTo(dst)
	if err != nil {
		t.Fatalf("DecryptTo: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty, got %d bytes", len(got))
	}
}

// 非加密文件必须能被识别出来。
func TestIsEncryptedFile(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "plain.db", []byte("x"))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}

	enc, err := IsEncryptedFile(dst)
	if err != nil || !enc {
		t.Fatalf("encrypted file not detected: %v %v", enc, err)
	}
	enc, err = IsEncryptedFile(src)
	if err != nil || enc {
		t.Fatalf("plain file reported as encrypted: %v %v", enc, err)
	}
}

// 加密文件权限必须是 0600：里面是全部对话。
func TestEncryptedFilePermissions(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	src := writeTemp(t, "plain.db", []byte("x"))
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(src, dst); err != nil {
		t.Fatalf("EncryptFile: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("permissions = %o, want 600", perm)
	}
}

// 加密失败时不能留下半成品。
func TestEncryptFailureLeavesNoPartialFile(t *testing.T) {
	c, _ := NewFileCipher(testPass)
	// 源文件不存在 → 加密失败。
	dst := filepath.Join(t.TempDir(), "enc.db.enc")
	if err := c.EncryptFile(filepath.Join(t.TempDir(), "missing.db"), dst); err == nil {
		t.Fatal("expected error for missing source")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("partial file left behind")
	}
	// 临时文件也不能留。
	entries, _ := os.ReadDir(filepath.Dir(dst))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}
