package runner

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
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

	// 直接调用本地系统的 OpenSSH 客户端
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
