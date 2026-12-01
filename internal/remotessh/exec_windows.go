//go:build windows

package remotessh

import (
	"os"
	"os/exec"
)

// ExecuteProcess starts a child process with attached standard streams as the Windows fallback.
func ExecuteProcess(binaryPath string, args []string) error {
	cmd := exec.Command(binaryPath, args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
