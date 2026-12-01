package runner

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode/utf16"

	"agents_management/internal/config"
)

// Runner provides a common interface for local and remote commands.
type Runner struct {
	Verbose        bool   // Print underlying command lines during execution.
	Quiet          bool   // Suppress non-error output.
	ConnectTimeout int    // SSH connection timeout in seconds; zero uses the system default.
	ControlPath    string // SSH ControlMaster socket path for reusing connections across commands.

	nodeEnvMu    sync.RWMutex
	nodeEnvCache map[string]*NodeEnv
}

// Result contains command execution output.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// NodeEnv describes the target node's OS and runtime environment.
type NodeEnv struct {
	OS        string `json:"os"`                    // Operating-system identifier, such as "darwin", "linux", or "windows".
	IsWindows bool   `json:"is_windows"`            // Whether the node runs Windows.
	GitShPath string `json:"git_sh_path,omitempty"` // Git's sh.exe path on Windows, used to work around OpenSSH single-quote handling.
}

// New creates a command runner.
func New(verbose, quiet bool) *Runner {
	return &Runner{
		Verbose: verbose,
		Quiet:   quiet,
	}
}

// RunLocal executes a local command and captures its output.
func (r *Runner) RunLocal(dir string, name string, args ...string) (*Result, error) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [local] (dir: %s) %s %s\n", dir, name, strings.Join(args, " "))
	}

	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if r.ControlPath != "" && name == "git" && os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(os.Environ(), fmt.Sprintf("GIT_SSH_COMMAND=ssh -S '%s' -o ControlMaster=auto -o ControlPersist=60s", r.ControlPath))
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	res := &Result{
		Stdout:   strings.TrimSpace(stdoutBuf.String()),
		Stderr:   strings.TrimSpace(stderrBuf.String()),
		ExitCode: 0,
	}

	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
		return res, fmt.Errorf("command failed: %s %s: %w\nstderr: %s", name, strings.Join(args, " "), err, res.Stderr)
	}

	return res, nil
}

const maxSSHArgCmdLen = 64 * 1024

// RunSSH executes a shell command on a remote node.
func (r *Runner) RunSSH(node, remoteCmd string) (*Result, error) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [ssh -> %s] %s\n", node, remoteCmd)
	}

	var sshArgs []string
	if r.ConnectTimeout > 0 {
		sshArgs = append(sshArgs, "-o", fmt.Sprintf("ConnectTimeout=%d", r.ConnectTimeout), "-o", "BatchMode=yes")
	}
	if r.ControlPath != "" {
		sshArgs = append(sshArgs, "-o", "ControlMaster=auto", "-o", fmt.Sprintf("ControlPath=%s", r.ControlPath), "-o", "ControlPersist=60s")
	}
	useStdin := len(remoteCmd) > maxSSHArgCmdLen
	if useStdin {
		sshArgs = append(sshArgs, node, "sh -s")
	} else {
		sshArgs = append(sshArgs, node, remoteCmd)
	}

	cmd := exec.Command("ssh", sshArgs...)
	if useStdin {
		cmd.Stdin = strings.NewReader(remoteCmd)
	}
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	res := &Result{
		Stdout:   strings.TrimSpace(stdoutBuf.String()),
		Stderr:   strings.TrimSpace(stderrBuf.String()),
		ExitCode: 0,
	}

	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
		return res, fmt.Errorf("remote ssh failed on node %s: %w\nstderr: %s", node, err, res.Stderr)
	}

	return res, nil
}

// EnsureControlMaster starts connection multiplexing if needed and returns a cleanup function.
// If an outer caller already owns ControlPath, return a no-op cleanup to preserve it.
func (r *Runner) EnsureControlMaster(node string) func() {
	if r.ControlPath != "" {
		return func() {}
	}
	sockPath := fmt.Sprintf("/tmp/am-ssh-%d-%%C.sock", os.Getpid())
	r.ControlPath = sockPath
	return func() {
		r.CloseControlMaster(node)
		r.ControlPath = ""
	}
}

// CloseControlMaster explicitly closes the multiplexed SSH connection.
func (r *Runner) CloseControlMaster(node string) {
	if r.ControlPath != "" {
		_ = exec.Command("ssh", "-O", "exit", "-o", fmt.Sprintf("ControlPath=%s", r.ControlPath), node).Run()
		_ = os.Remove(r.ControlPath)
	}
}

// RunLocalStreamInPipe streams a Reader into a local command's stdin, such as tar input.
func (r *Runner) RunLocalStreamInPipe(dir string, stdin io.Reader, name string, args ...string) (*Result, error) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [local-pipe-in] (dir: %s) %s %s\n", dir, name, strings.Join(args, " "))
	}

	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if r.ControlPath != "" && name == "git" && os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(os.Environ(), fmt.Sprintf("GIT_SSH_COMMAND=ssh -S '%s' -o ControlMaster=auto -o ControlPersist=60s", r.ControlPath))
	}
	cmd.Stdin = stdin

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	res := &Result{
		Stdout:   strings.TrimSpace(stdoutBuf.String()),
		Stderr:   strings.TrimSpace(stderrBuf.String()),
		ExitCode: 0,
	}

	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
		return res, fmt.Errorf("piped command failed: %w\nstderr: %s", err, res.Stderr)
	}

	return res, nil
}

// EncodePowerShell encodes a script as UTF-16LE Base64 for PowerShell -EncodedCommand.
// This avoids cmd.exe truncation and escaping of newlines, quotes, and special characters over SSH.
func EncodePowerShell(script string) string {
	runes := utf16.Encode([]rune(script))
	buf := make([]byte, len(runes)*2)
	for i, r := range runes {
		buf[i*2] = byte(r)
		buf[i*2+1] = byte(r >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// RunPowerShell executes an encoded PowerShell script on a Windows remote node.
// Suppress progress messages by default to avoid CLIXML output contamination.
func (r *Runner) RunPowerShell(node, script string) (*Result, error) {
	fullScript := "$ProgressPreference = 'SilentlyContinue';\n" + script
	encoded := EncodePowerShell(fullScript)
	cmd := "powershell -NoProfile -EncodedCommand " + encoded
	return r.RunSSH(node, cmd)
}

// DetectNodeEnv checks in-process and nodes.json caches for the node's OS.
// Probe and persist on the first lookup; use RefreshNodeEnv after an OS-related failure.
func (r *Runner) DetectNodeEnv(node string) (*NodeEnv, error) {
	// 1. Check the in-process cache.
	r.nodeEnvMu.RLock()
	if r.nodeEnvCache != nil {
		if cached, ok := r.nodeEnvCache[node]; ok && cached != nil {
			r.nodeEnvMu.RUnlock()
			copyEnv := *cached
			return &copyEnv, nil
		}
	}
	r.nodeEnvMu.RUnlock()

	// 2. Check the global disk cache.
	if diskEnv, ok := loadNodeEnvFromDisk(node); ok && diskEnv != nil {
		r.cacheNodeEnvMemory(node, diskEnv)
		copyEnv := *diskEnv
		return &copyEnv, nil
	}

	// 3. Probe for the first time and persist the result.
	return r.RefreshNodeEnv(node)
}

// RefreshNodeEnv probes over SSH without using caches and updates both caches on success.
func (r *Runner) RefreshNodeEnv(node string) (*NodeEnv, error) {
	// Try uname -s to identify POSIX systems.
	res, err := r.RunSSH(node, "uname -s")
	if err == nil {
		out := strings.ToLower(strings.TrimSpace(res.Stdout))
		if out != "" && !strings.Contains(out, "windows") && !strings.Contains(out, "mingw") && !strings.Contains(out, "msys") && !strings.Contains(out, "cygwin") {
			env := &NodeEnv{
				OS:        out,
				IsWindows: false,
			}
			r.cacheNodeEnv(node, env)
			return env, nil
		}
	}

	// If uname fails or identifies Windows, probe PowerShell and locate Git's sh.exe.
	psProbeCmd := `$g = (Get-Command git -ErrorAction SilentlyContinue).Source; if ($g) { $s = Join-Path (Split-Path (Split-Path $g)) 'bin\sh.exe'; if (Test-Path $s) { Write-Output $s } }`
	psRes, psErr := r.RunPowerShell(node, psProbeCmd)
	if psErr == nil {
		shPath := strings.TrimSpace(psRes.Stdout)
		if shPath == "" {
			shPath = `C:\Program Files\Git\bin\sh.exe`
		}
		env := &NodeEnv{
			OS:        "windows",
			IsWindows: true,
			GitShPath: shPath,
		}
		r.cacheNodeEnv(node, env)
		return env, nil
	}

	return nil, fmt.Errorf("failed to detect OS environment on node %s (uname error: %v, powershell error: %v)", node, err, psErr)
}

// InvalidateNodeEnv clears a node's in-memory and nodes.json OS caches.
func (r *Runner) InvalidateNodeEnv(node string) {
	r.nodeEnvMu.Lock()
	if r.nodeEnvCache != nil {
		delete(r.nodeEnvCache, node)
	}
	r.nodeEnvMu.Unlock()

	if mgr, err := config.New(); err == nil {
		_ = mgr.ClearNodeEnv(node)
	}
}

func (r *Runner) cacheNodeEnvMemory(node string, env *NodeEnv) {
	if env == nil {
		return
	}
	r.nodeEnvMu.Lock()
	defer r.nodeEnvMu.Unlock()
	if r.nodeEnvCache == nil {
		r.nodeEnvCache = make(map[string]*NodeEnv)
	}
	copyEnv := *env
	r.nodeEnvCache[node] = &copyEnv
}

func (r *Runner) cacheNodeEnv(node string, env *NodeEnv) {
	if env == nil {
		return
	}
	r.cacheNodeEnvMemory(node, env)

	if mgr, err := config.New(); err == nil {
		_ = mgr.SetNodeEnv(node, env.OS, env.GitShPath)
	}
}

func loadNodeEnvFromDisk(node string) (*NodeEnv, bool) {
	mgr, err := config.New()
	if err != nil {
		return nil, false
	}
	osName, gitSh, ok := mgr.GetNodeEnv(node)
	if !ok {
		return nil, false
	}
	return &NodeEnv{
		OS:        osName,
		IsWindows: strings.EqualFold(osName, "windows"),
		GitShPath: gitSh,
	}, true
}
