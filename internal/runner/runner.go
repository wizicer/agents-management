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
	Verbose bool // 是否在执行时打印底层调用的命令行
	Quiet   bool // 是否静默非错误输出
}

// Result 保存命令执行结果
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// NodeEnv 记录目标节点的操作系统与运行时特征
type NodeEnv struct {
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

	cmd := exec.Command("ssh", node, remoteCmd)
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
	// 尝试运行 uname -s 探测 POSIX 系统 (Linux / macOS)
	res, err := r.RunSSH(node, "uname -s")
	if err == nil {
		out := strings.ToLower(res.Stdout)
		if strings.Contains(out, "darwin") || strings.Contains(out, "linux") {
			return &NodeEnv{IsWindows: false}, nil
		}
	}

	// 若 uname 失败，测试 Windows 环境
	// 在 Windows 上通过 PowerShell 动态探测 Git 的 sh.exe 路径
	psProbeCmd := `$g = (Get-Command git -ErrorAction SilentlyContinue).Source; if ($g) { $s = Join-Path (Split-Path (Split-Path $g)) 'bin\sh.exe'; if (Test-Path $s) { Write-Output $s } }`
	psRes, psErr := r.RunPowerShell(node, psProbeCmd)
	if psErr == nil && len(strings.TrimSpace(psRes.Stdout)) > 0 {
		shPath := strings.TrimSpace(psRes.Stdout)
		return &NodeEnv{
			IsWindows: true,
			GitShPath: shPath,
		}, nil
	}

	// 降级假定 Windows 默认路径
	return &NodeEnv{
		IsWindows: true,
		GitShPath: `C:\Program Files\Git\bin\sh.exe`,
	}, nil
}
