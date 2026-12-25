//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package main

import "errors"

// 其他系统（如 Windows）：不支持关闭回显，readPassword 会退回明文读取并警告。
func disableEcho(fd int) (restore func(), err error) {
	return nil, errors.New("本平台不支持关闭终端回显")
}
