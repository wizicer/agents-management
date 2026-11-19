package runner

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf16"
)

// Runner 提供本地与远程命令调用的统一执行器
type Runner struct {
	Verbose        bool   // 是否在执行时打印底层调用的命令行
	Quiet          bool   // 是否静默非错误输出
	ConnectTimeout int    // SSH 连接超时秒数 (0 表示使用系统默认)
	ControlPath    string // SSH ControlMaster 套接字路径 (用于多轮 SSH 命令高效率复用长连接)
}

// Result 保存命令执行结果
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// NodeEnv 记录目标节点的操作系统与运行时特征
type NodeEnv struct {
	OS        string // 操作系统标识 (如 "darwin", "linux", "windows")
	IsWindows bool
	GitShPath string // Windows 环境下 Git 的 sh.exe 路径 (用于绕过 OpenSSH 单引号缺陷)
}

// New 创建命令执行器实例
func New(verbose, quiet bool) *Runner {
	return &Runner{
		Verbose: verbose,
		Quiet:   quiet,
	}
}

// RunLocal 执行本地命令并捕获输出
func (r *Runner) RunLocal(dir string, name string, args ...string) (*Result, error) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [local] (dir: %s) %s %s\n", dir, name, strings.Join(args, " "))
	}

	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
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

// RunSSH 在远端节点上执行 shell 命令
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
	sshArgs = append(sshArgs, node, remoteCmd)

	cmd := exec.Command("ssh", sshArgs...)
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

// CloseControlMaster 主动退出并关闭用于连接复用的 SSH ControlMaster socket
func (r *Runner) CloseControlMaster(node string) {
	if r.ControlPath != "" {
		_ = exec.Command("ssh", "-O", "exit", "-o", fmt.Sprintf("ControlPath=%s", r.ControlPath), node).Run()
		_ = os.Remove(r.ControlPath)
	}
}

// RunLocalStreamInPipe 支持将 Reader 数据通过 stdin 管道灌入本地命令（用于 tar 流式传输）
func (r *Runner) RunLocalStreamInPipe(dir string, stdin io.Reader, name string, args ...string) (*Result, error) {
	if r.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [local-pipe-in] (dir: %s) %s %s\n", dir, name, strings.Join(args, " "))
	}

	cmd := exec.Command(name, args...)
	if dir != "" {
		cmd.Dir = dir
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

// EncodePowerShell 将脚本转换为 PowerShell -EncodedCommand 所需的 UTF-16LE Base64 编码
// 能够彻底避免 Windows cmd.exe 在 SSH 传输中对换行符、引号、特殊符号的截断和转义问题
func EncodePowerShell(script string) string {
	runes := utf16.Encode([]rune(script))
	buf := make([]byte, len(runes)*2)
	for i, r := range runes {
		buf[i*2] = byte(r)
		buf[i*2+1] = byte(r >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// RunPowerShell 在 Windows 远端节点上通过 EncodedCommand 可靠执行 PowerShell 脚本
// 默认注入 $ProgressPreference = 'SilentlyContinue' 以消除 CLIXML 进度流污染
func (r *Runner) RunPowerShell(node, script string) (*Result, error) {
	fullScript := "$ProgressPreference = 'SilentlyContinue';\n" + script
	encoded := EncodePowerShell(fullScript)
	cmd := "powershell -NoProfile -EncodedCommand " + encoded
	return r.RunSSH(node, cmd)
}

// DetectNodeEnv 动态探测远端目标主机的操作系统类型与环境
func (r *Runner) DetectNodeEnv(node string) (*NodeEnv, error) {
	// 尝试运行 uname -s 探测 POSIX 系统 (Linux / macOS / FreeBSD / OpenBSD / SunOS 等)
	res, err := r.RunSSH(node, "uname -s")
	if err == nil {
		out := strings.ToLower(strings.TrimSpace(res.Stdout))
		if out != "" && !strings.Contains(out, "windows") && !strings.Contains(out, "mingw") && !strings.Contains(out, "msys") && !strings.Contains(out, "cygwin") {
			return &NodeEnv{
				OS:        out,
				IsWindows: false,
			}, nil
		}
	}

	// 若 uname 失败或输出 Windows 子系统，测试 Windows PowerShell 环境并探测 Git sh.exe 路径
	psProbeCmd := `$g = (Get-Command git -ErrorAction SilentlyContinue).Source; if ($g) { $s = Join-Path (Split-Path (Split-Path $g)) 'bin\sh.exe'; if (Test-Path $s) { Write-Output $s } }`
	psRes, psErr := r.RunPowerShell(node, psProbeCmd)
	if psErr == nil {
		shPath := strings.TrimSpace(psRes.Stdout)
		if shPath == "" {
			shPath = `C:\Program Files\Git\bin\sh.exe`
		}
		return &NodeEnv{
			OS:        "windows",
			IsWindows: true,
			GitShPath: shPath,
		}, nil
	}

	return nil, fmt.Errorf("failed to detect OS environment on node %s (uname error: %v, powershell error: %v)", node, err, psErr)
}
