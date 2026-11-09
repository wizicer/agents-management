package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Info 保存当前工作区的核心定位信息
type Info struct {
	RepoRoot string // 当前 Git 仓库绝对路径
	RelPath  string // 相对于 ~/Works/ 的规范化相对路径 (POSIX 格式斜杠)
	Branch   string // 当前签出的工作分支名称
}

// DetectContext 自动探测当前工作目录下的 Git 仓库上下文，并对齐 ~/Works/ 规范
func DetectContext() (*Info, error) {
	// 1. 获取当前 Git 仓库的顶层根目录
	repoRoot, err := getGitRoot()
	if err != nil {
		return nil, fmt.Errorf("current directory is not inside a git repository: %w", err)
	}

	// 2. 获取 Works 根基准 (Windows 下固定为 C:\Works，macOS/Linux 为 ~/Works)
	var worksRoot string
	if os.PathSeparator == '\\' {
		worksRoot = `C:\Works`
	} else {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("unable to determine user home directory: %w", err)
		}
		worksRoot = filepath.Join(homeDir, "Works")
	}

	// 3. 校验 Git 根目录是否位于 ~/Works/ 之下
	relPath, err := filepath.Rel(worksRoot, repoRoot)
	if err != nil || strings.HasPrefix(relPath, "..") || relPath == "." {
		return nil, fmt.Errorf("repository %q is not located under ~/Works/ (detected: %q)", repoRoot, worksRoot)
	}

	// 4. 将相对路径统一转换为 POSIX 标准正斜杠格式 (跨 OS 规范化)
	normalizedRelPath := filepath.ToSlash(relPath)

	// 5. 获取当前活跃分支名称
	branch, err := getCurrentBranch(repoRoot)
	if err != nil {
		// 若无法获取当前分支（例如 detached HEAD），退回为 HEAD
		branch = "HEAD"
	}

	return &Info{
		RepoRoot: repoRoot,
		RelPath:  normalizedRelPath,
		Branch:   branch,
	}, nil
}

// getGitRoot 调用 git rev-parse 获取顶层根目录
func getGitRoot() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", errors.New(strings.TrimSpace(stderr.String()))
	}

	root := strings.TrimSpace(stdout.String())
	return filepath.Clean(root), nil
}

// getCurrentBranch 获取指定 Git 仓库的当前分支名称
func getCurrentBranch(repoDir string) (string, error) {
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = repoDir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		return "", err
	}

	branch := strings.TrimSpace(stdout.String())
	if branch == "" {
		return "HEAD", nil
	}
	return branch, nil
}
