//go:build !windows

package remotessh

import (
	"os"
	"syscall"
)

// ExecuteProcess 使用指定的参数将当前进程镜像替换为目标二进制（零额外内存常驻，原生接管 TTY）
func ExecuteProcess(binaryPath string, args []string) error {
	return syscall.Exec(binaryPath, args, os.Environ())
}
