//go:build !windows

package remotessh

import (
	"os"
	"syscall"
)

// ExecuteProcess replaces this process with the target executable and transfers terminal control.
func ExecuteProcess(binaryPath string, args []string) error {
	return syscall.Exec(binaryPath, args, os.Environ())
}
