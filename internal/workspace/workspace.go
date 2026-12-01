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

// Info identifies the current workspace.
type Info struct {
	RepoRoot  string // Absolute Git root, or the current directory when Git is not initialized.
	RelPath   string // Path relative to the Works root with POSIX separators.
	Branch    string // Current checked-out branch, or empty outside a Git repository.
	IsGitRepo bool   // Whether the workspace is a Git repository.
}

// DetectContext discovers the Git workspace and checks its location under the Works root.
func DetectContext() (*Info, error) {
	// 1. Resolve the platform's Works root, honoring AM_WORKS_ROOT.
	worksRoot, err := getWorksRoot()
	if err != nil {
		return nil, err
	}
	if realWorksRoot, err := filepath.EvalSymlinks(worksRoot); err == nil {
		worksRoot = realWorksRoot
	}

	// 2. Find the current Git repository's top-level directory.
	repoRoot, err := getGitRoot()
	if err == nil {
		if realRepoRoot, err := filepath.EvalSymlinks(repoRoot); err == nil {
			repoRoot = realRepoRoot
		}

		// Require the Git root to be beneath the Works root.
		relPath, err := filepath.Rel(worksRoot, repoRoot)
		if err != nil || strings.HasPrefix(relPath, "..") {
			return nil, fmt.Errorf("repository %q is not located under ~/Works/ (detected: %q)", repoRoot, worksRoot)
		}
		if relPath == "." {
			return nil, fmt.Errorf("cannot operate directly in the root ~/Works/ directory; please navigate to a project subdirectory")
		}

		// Normalize path separators to POSIX slashes for cross-platform indexing.
		normalizedRelPath := filepath.ToSlash(relPath)

		// Read the active branch.
		branch, err := GetCurrentBranch(repoRoot)
		if err != nil {
			// Fall back to HEAD if branch discovery fails, such as in detached HEAD state.
			branch = "HEAD"
		}

		return &Info{
			RepoRoot:  repoRoot,
			RelPath:   normalizedRelPath,
			Branch:    branch,
			IsGitRepo: true,
		}, nil
	}

	// 3. Outside Git, require the current working directory to be beneath the Works root.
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

// GetWorksRoot returns the Works root directory.
func GetWorksRoot() (string, error) {
	return getWorksRoot()
}

// getWorksRoot resolves the Works root directory.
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

// getGitRoot calls git rev-parse --show-toplevel.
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

// GetCurrentBranch reads the active branch name in a repository.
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

// DetectFirstCommitHash returns a repository's root commit, or empty if unavailable.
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
