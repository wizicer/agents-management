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
	RepoRoot  string // 当前 Git 仓库绝对路径（或未初始化 Git 时的当前工作目录）
	RelPath   string // 相对于 ~/Works/ 的规范化相对路径 (POSIX 格式斜杠)
	Branch    string // 当前签出的工作分支名称 (未初始化 Git 时为空)
	IsGitRepo bool   // 当前工作区是否已初始化为 Git 仓库
}

// DetectContext 自动探测当前工作目录下的 Git 仓库上下文，并对齐 ~/Works/ 规范
func DetectContext() (*Info, error) {
	// 1. 获取 Works 根基准 (Windows 下固定为 C:\Works，macOS/Linux 为 ~/Works，支持 AM_WORKS_ROOT 环境变量重载)
	worksRoot, err := getWorksRoot()
	if err != nil {
		return nil, err
	}
	if realWorksRoot, err := filepath.EvalSymlinks(worksRoot); err == nil {
		worksRoot = realWorksRoot
	}

	// 2. 尝试获取当前 Git 仓库的顶层根目录
	repoRoot, err := getGitRoot()
	if err == nil {
		if realRepoRoot, err := filepath.EvalSymlinks(repoRoot); err == nil {
			repoRoot = realRepoRoot
		}

		// 校验 Git 根目录是否位于 Works 根目录之下
		relPath, err := filepath.Rel(worksRoot, repoRoot)
		if err != nil || strings.HasPrefix(relPath, "..") {
			return nil, fmt.Errorf("repository %q is not located under ~/Works/ (detected: %q)", repoRoot, worksRoot)
		}
		if relPath == "." {
			return nil, fmt.Errorf("cannot operate directly in the root ~/Works/ directory; please navigate to a project subdirectory")
		}

		// 将相对路径统一转换为 POSIX 标准正斜杠格式 (跨 OS 规范化)
		normalizedRelPath := filepath.ToSlash(relPath)

		// 获取当前活跃分支名称
		branch, err := GetCurrentBranch(repoRoot)
		if err != nil {
			// 若无法获取当前分支（例如 detached HEAD），退回为 HEAD
			branch = "HEAD"
		}

		return &Info{
			RepoRoot:  repoRoot,
			RelPath:   normalizedRelPath,
			Branch:    branch,
			IsGitRepo: true,
		}, nil
	}

	// 3. 当前目录不在 Git 仓库内，退回检查当前工作目录 (os.Getwd) 是否在 Works 根目录之下
	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		return nil, fmt.Errorf("failed to get current working directory: %w", cwdErr)
	}
	cleanCwd := filepath.Clean(cwd)
	if realCwd, err := filepath.EvalSymlinks(cleanCwd); err == nil {
		cleanCwd = realCwd
	}

	relPath, errRel := filepath.Rel(worksRoot, cleanCwd)
	if errRel != nil || strings.HasPrefix(relPath, "..") {
		return nil, fmt.Errorf("current directory %q is not inside a git repository and not located under ~/Works/ (detected: %q)", cleanCwd, worksRoot)
	}
	if relPath == "." {
		return nil, fmt.Errorf("cannot operate directly in the root ~/Works/ directory; please navigate to a project subdirectory")
	}

	normalizedRelPath := filepath.ToSlash(relPath)

	return &Info{
		RepoRoot:  cleanCwd,
		RelPath:   normalizedRelPath,
		Branch:    "",
		IsGitRepo: false,
	}, nil
}

// GetWorksRoot 返回 Works 根基准路径
func GetWorksRoot() (string, error) {
	return getWorksRoot()
}

// getWorksRoot 返回 Works 根基准路径
func getWorksRoot() (string, error) {
	if envRoot := os.Getenv("AM_WORKS_ROOT"); envRoot != "" {
		return filepath.Clean(envRoot), nil
	}
	if os.PathSeparator == '\\' {
		return `C:\Works`, nil
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("unable to determine user home directory: %w", err)
	}
	return filepath.Join(homeDir, "Works"), nil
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

// GetCurrentBranch 获取指定 Git 仓库的当前分支名称
func GetCurrentBranch(repoDir string) (string, error) {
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

// DetectFirstCommitHash 获取指定 Git 仓库的根提交（第一个 commit）hash，无提交或非仓库时返回空字符串。
func DetectFirstCommitHash(repoDir string) string {
	cmd := exec.Command("git", "rev-list", "--max-parents=0", "HEAD")
	cmd.Dir = repoDir
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		h := strings.TrimSpace(line)
		if h != "" {
			return h
		}
	}
	return ""
}
