// Package main 是麦浪的服务入口。
//
// 除了启动服务，还提供 crypt 子命令给运维脚本用：
//
//	mailang-server crypt encrypt <明文> <密文>      加密一个文件
//	mailang-server crypt decrypt <密文> <明文>      解密一个文件
//	mailang-server crypt is-encrypted <文件>        判断是否加密备份（退出码 0/1）
//
// 为什么要有这些子命令：**加密格式必须只有一处实现**。
//
// 备份加密的格式定义在 internal/platform/security/filecipher.go。
// 如果 shell 脚本自己用 openssl 重新实现一遍，
// 两边的分块方式、nonce 构造、结尾标记迟早会不一致——
// 然后恢复时就会莫名其妙地失败。
//
// 所以脚本一律调用这个二进制，格式只有一份。
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/mailang/mailang-server/internal/app"
	"github.com/mailang/mailang-server/internal/platform/security"
)

func main() {
	// 子命令必须在启动服务之前拦截。
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "crypt":
			os.Exit(runCrypt(os.Args[2:]))
		case "help", "-h", "--help":
			usage()
			os.Exit(0)
		}
	}
	if err := app.Run(); err != nil {
		log.Fatalf("[mailang] server exited: %v", err)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `麦浪 AI Workspace

用法：
  mailang-server                     启动服务
  mailang-server crypt encrypt <明文> <密文>    加密文件（口令取自 MAILANG_BACKUP_PASSPHRASE）
  mailang-server crypt decrypt <密文> <明文>    解密文件
  mailang-server crypt is-encrypted <文件>      判断是否加密备份（是则退出码 0，否则 1）`)
}

// runCrypt 处理 crypt 子命令，返回进程退出码。
func runCrypt(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "crypt 需要子命令：encrypt / decrypt / is-encrypted")
		return 2
	}
	switch args[0] {
	case "encrypt":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "用法：crypt encrypt <明文> <密文>")
			return 2
		}
		pass := os.Getenv("MAILANG_BACKUP_PASSPHRASE")
		if pass == "" {
			fmt.Fprintln(os.Stderr, "缺少 MAILANG_BACKUP_PASSPHRASE")
			return 2
		}
		cipher, err := security.NewFileCipher(pass)
		if err != nil {
			fmt.Fprintf(os.Stderr, "初始化加密器失败: %v\n", err)
			return 1
		}
		if err := cipher.EncryptFile(args[1], args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "加密失败: %v\n", err)
			return 1
		}
		return 0

	case "decrypt":
		if len(args) != 3 {
			fmt.Fprintln(os.Stderr, "用法：crypt decrypt <密文> <明文>")
			return 2
		}
		pass := os.Getenv("MAILANG_BACKUP_PASSPHRASE")
		if pass == "" {
			fmt.Fprintln(os.Stderr, "缺少 MAILANG_BACKUP_PASSPHRASE")
			return 2
		}
		cipher, err := security.NewFileCipher(pass)
		if err != nil {
			fmt.Fprintf(os.Stderr, "初始化加密器失败: %v\n", err)
			return 1
		}
		if err := cipher.DecryptFile(args[1], args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "解密失败: %v\n", err)
			return 1
		}
		return 0

	case "is-encrypted":
		if len(args) != 2 {
			fmt.Fprintln(os.Stderr, "用法：crypt is-encrypted <文件>")
			return 2
		}
		encrypted, err := security.IsEncryptedFile(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取文件头失败: %v\n", err)
			return 2
		}
		if encrypted {
			return 0
		}
		return 1

	default:
		fmt.Fprintf(os.Stderr, "未知 crypt 子命令：%s\n", args[0])
		return 2
	}
}
