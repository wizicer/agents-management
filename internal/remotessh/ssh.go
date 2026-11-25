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

// BuildETArgs 生成用于连接远程节点的 et (Eternal Terminal) 可执行文件路径及完整命令行参数。
func BuildETArgs(node string, relPath string, isWindows bool, remoteCmd string) (string, []string, error) {
	if strings.TrimSpace(node) == "" {
		return "", nil, fmt.Errorf("node cannot be empty")
	}

	etPath, err := exec.LookPath("et")
	if err != nil {
		return "", nil, fmt.Errorf("et binary not found in PATH: %w", err)
	}

	normRel := strings.Trim(strings.ReplaceAll(relPath, "\\", "/"), "/")

	var targetScript string
	if isWindows {
		_, sshArgs, err := buildWindowsArgs(etPath, node, normRel, remoteCmd)
		if err != nil {
			return "", nil, err
		}
		targetScript = sshArgs[len(sshArgs)-1]
	} else {
		_, sshArgs, err := buildPOSIXArgs(etPath, node, normRel, remoteCmd)
		if err != nil {
			return "", nil, err
		}
		targetScript = sshArgs[len(sshArgs)-1]
	}

	if remoteCmd == "" {
		return etPath, []string{"et", "-t", node, targetScript}, nil
	}
	return etPath, []string{"et", node, targetScript}, nil
}

func buildPOSIXArgs(sshPath, node, normRel, remoteCmd string) (string, []string, error) {
	// 环境完整载入脚本：按序显式 source 用户的 profile 和 rc 配置文件
	// 确保所有环境变量（如 API Keys、Tokens、代理配置）与 PATH 补充路径全部就位
	envLoader := "for f in /etc/profile ~/.profile ~/.bash_profile ~/.bashrc ~/.zshenv ~/.zprofile ~/.zshrc; do [ -f \"$f\" ] && . \"$f\" 2>/dev/null; done"

	var targetScript string
	if normRel == "" {
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("cd ~/Works 2>/dev/null || cd ~; %s; exec ${SHELL:-bash} -l -i", envLoader)
		} else {
			targetScript = fmt.Sprintf("cd ~/Works 2>/dev/null || cd ~; %s; %s", envLoader, remoteCmd)
		}
	} else {
		remoteDir := fmt.Sprintf("~/Works/%s", normRel)
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("d=%s; if [ -d \"$d\" ]; then cd \"$d\"; else echo \"⚠️  Remote workspace not found at %s, landing in ~/Works\"; cd ~/Works 2>/dev/null || cd ~; fi; %s; exec ${SHELL:-bash} -l -i", remoteDir, remoteDir, envLoader)
		} else {
			targetScript = fmt.Sprintf("d=%s; if [ -d \"$d\" ]; then cd \"$d\"; else cd ~/Works 2>/dev/null || cd ~; fi; %s; %s", remoteDir, envLoader, remoteCmd)
		}
	}

	if remoteCmd == "" {
		// 交互式终端模式：分配伪终端 (-t)
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// 命令透传模式
	return sshPath, []string{"ssh", node, targetScript}, nil
}

func buildWindowsArgs(sshPath, node, normRel, remoteCmd string) (string, []string, error) {
	// Windows PowerShell 用户配置加载
	envLoader := "if (Test-Path $PROFILE) { . $PROFILE };"

	var targetScript string
	if normRel == "" {
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("powershell -NoExit -Command \"%s if (Test-Path 'C:/Works') { Set-Location 'C:/Works' }\"", envLoader)
		} else {
			targetScript = fmt.Sprintf("powershell -Command \"%s if (Test-Path 'C:/Works') { Set-Location 'C:/Works' }; %s\"", envLoader, remoteCmd)
		}
	} else {
		remoteDir := fmt.Sprintf("C:/Works/%s", normRel)
		if remoteCmd == "" {
			targetScript = fmt.Sprintf("powershell -NoExit -Command \"%s if (Test-Path '%s') { Set-Location '%s' } else { Write-Host '⚠️  Remote workspace not found at %s, landing in C:/Works'; if (Test-Path 'C:/Works') { Set-Location 'C:/Works' } }\"", envLoader, remoteDir, remoteDir, remoteDir)
		} else {
			targetScript = fmt.Sprintf("powershell -Command \"%s if (Test-Path '%s') { Set-Location '%s' } else { if (Test-Path 'C:/Works') { Set-Location 'C:/Works' } }; %s\"", envLoader, remoteDir, remoteDir, remoteCmd)
		}
	}

	if remoteCmd == "" {
		// 交互式终端模式：带 -t
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// 命令透传模式
	return sshPath, []string{"ssh", node, targetScript}, nil
}
