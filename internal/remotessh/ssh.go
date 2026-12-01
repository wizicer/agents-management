package remotessh

import (
	"fmt"
	"os/exec"
	"strings"
)

// BuildSSHArgs resolves the ssh executable and arguments for a remote connection.
// node is the remote alias configured in ~/.ssh/config.
// relPath is relative to the Works root; an empty path selects the root itself.
// isWindows indicates whether the remote node runs Windows.
// remoteCmd runs inside the remote project; an empty value opens an interactive terminal.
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

// BuildETArgs resolves the Eternal Terminal executable and remote connection arguments.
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
	// Load the user's profile and shell startup files in order.
	// Load environment variables, credentials, proxy settings, and PATH additions.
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
		// Interactive mode: allocate a pseudo-terminal.
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// Command forwarding mode.
	return sshPath, []string{"ssh", node, targetScript}, nil
}

func buildWindowsArgs(sshPath, node, normRel, remoteCmd string) (string, []string, error) {
	// Load the Windows PowerShell user profile.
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
		// Interactive mode with a pseudo-terminal.
		return sshPath, []string{"ssh", "-t", node, targetScript}, nil
	}
	// Command forwarding mode.
	return sshPath, []string{"ssh", node, targetScript}, nil
}
