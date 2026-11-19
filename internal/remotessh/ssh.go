package remotessh

import (
	"fmt"
	"os/exec"
	"strings"
)

// BuildSSHArgs 生成用于连接远程节点的 ssh 可执行文件路径及完整命令行参数。
// node: 远程节点名称 (configured in ~/.ssh/config)
// relPath: 相对于 Works 根目录的相对路径 (若为空则代表停留在 Works 根目录)
// isWindows: 远程节点是否为 Windows 系统
// remoteCmd: 待在远程工程目录下执行的命令 (若为空则启动交互式终端并分配 TTY)
func BuildSSHArgs(node string, relPath string, isWindows bool, remoteCmd string) (string, []string, error) {
	if strings.TrimSpace(node) == "" {
		return "", nil, fmt.Errorf("node cannot be empty")
	}

	sshPath, err := exec.LookPath("ssh")
	if err != nil {
		return "", nil, fmt.Errorf("ssh binary not found in PATH: %w", err)
	}

	normRel := strings.Trim(strings.ReplaceAll(relPath, "\\", "/"), "/")

	if isWindows {
		return buildWindowsArgs(sshPath, node, normRel, remoteCmd)
	}
	return buildPOSIXArgs(sshPath, node, normRel, remoteCmd)
}

func buildPOSIXArgs(sshPath, node, normRel, remoteCmd string) (string, []string, error) {
	var targetScript string
	if normRel == "" {
		if remoteCmd == "" {
			targetScript = "cd ~/Works 2>/dev/null || cd ~; exec ${SHELL:-bash} -l"
		} else {
			targetScript = fmt.Sprintf("cd ~/Works 2>/dev/null || cd ~; %s", remoteCmd)
		}
	} else {
		remoteDir := fmt.Sprintf("~/Works/%s", normRel)
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("d=%s; if [ -d \"$d\" ]; then cd \"$d\"; else echo \"⚠️  Remote workspace not found at %s, landing in ~/Works\"; cd ~/Works 2>/dev/null || cd ~; fi; exec ${SHELL:-bash} -l", remoteDir, remoteDir)
		} else {
			targetScript = fmt.Sprintf("d=%s; if [ -d \"$d\" ]; then cd \"$d\"; else cd ~/Works 2>/dev/null || cd ~; fi; %s", remoteDir, remoteCmd)
		}
	}

	if remoteCmd == "" {
		// 交互式终端模式：分配伪终端 (-t)
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// 命令透传模式：直接执行命令并传递标准输出/标准错误
	return sshPath, []string{"ssh", node, targetScript}, nil
}

func buildWindowsArgs(sshPath, node, normRel, remoteCmd string) (string, []string, error) {
	var targetScript string
	if normRel == "" {
		if remoteCmd == "" {
			targetScript = "powershell -NoExit -Command \"if (Test-Path 'C:/Works') { Set-Location 'C:/Works' }\""
		} else {
			targetScript = fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path 'C:/Works') { Set-Location 'C:/Works' }; %s\"", remoteCmd)
		}
	} else {
		remoteDir := fmt.Sprintf("C:/Works/%s", normRel)
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("powershell -NoExit -Command \"if (Test-Path '%s') { Set-Location '%s' } else { Write-Host '⚠️  Remote workspace not found at %s, landing in C:/Works'; if (Test-Path 'C:/Works') { Set-Location 'C:/Works' } }\"", remoteDir, remoteDir, remoteDir)
		} else {
			targetScript = fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path '%s') { Set-Location '%s' } else { if (Test-Path 'C:/Works') { Set-Location 'C:/Works' } }; %s\"", remoteDir, remoteDir, remoteCmd)
		}
	}

	if remoteCmd == "" {
		// 交互式终端模式
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// 命令透传模式
	return sshPath, []string{"ssh", node, targetScript}, nil
}
