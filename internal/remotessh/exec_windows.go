//go:build windows

package remotessh

import (
	"os"
	"os/exec"
)

// ExecuteProcess 在 Windows 下作为回退方案，启动进程并直通标准输入输出
func ExecuteProcess(binaryPath string, args []string) error {
	cmd := exec.Command(binaryPath, args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
