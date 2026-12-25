package main

import (
	"fmt"
	"os"
	"strings"
)

// readPassword 从终端读取一行密码并关闭回显（纯标准库实现，不引入新依赖）。
// stdin 不是终端、平台不支持或 ioctl 失败时回退为明文读取并警告。
//
// 关闭回显依赖各系统不同的 termios ioctl 常量（Linux 是 TCGETS/TCSETS，
// macOS 与 BSD 是 TIOCGETA/TIOCSETA），平台相关部分在 termios_linux.go /
// termios_bsd.go / termios_other.go 的 disableEcho 里；v0.4.3 之前这里写死
// 了 Linux 常量，macOS 上无法编译。
func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	restore, err := disableEcho(int(os.Stdin.Fd()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "（警告：无法关闭终端回显，输入内容将可见）")
		line, rerr := stdinReader.ReadString('\n')
		return strings.TrimRight(line, "\r\n"), rerr
	}
	defer restore()
	line, err := stdinReader.ReadString('\n')
	fmt.Fprintln(os.Stderr)
	return strings.TrimRight(line, "\r\n"), err
}
