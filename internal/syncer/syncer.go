package syncer

import (
	"fmt"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// PushOptions 保存 push 命令的选项
type PushOptions struct {
	Branch     string
	NoCheckout bool
	Force      bool
}

// PullOptions 保存 pull 命令的选项
type PullOptions struct {
	Branch string
	Rebase bool
}

// Syncer 提供 Git 增量推送与拉取的业务协调器
type Syncer struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New 创建 Syncer 实例
func New(r *runner.Runner, ws *workspace.Info) *Syncer {
	return &Syncer{
		Runner: r,
		WS:     ws,
	}
}

// Push 执行向远端节点的增量推送流转 (遵循 AAAB + 冷启动全自动规范)
func (s *Syncer) Push(node string, opts PushOptions) error {
	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	// 1. 探测远端 Bare 仓库是否存在，若不存在则冷启动自动创建
	checkBareCmd := fmt.Sprintf("test -d %s", remoteBare)
	_, err := s.Runner.RunSSH(node, checkBareCmd)
	if err != nil {
		if !s.Runner.Quiet {
			fmt.Printf("📦 Initializing remote bare repository at %s on %s...\n", remoteBare, node)
		}
		initBareCmd := fmt.Sprintf("mkdir -p %s && git init --bare %s", remoteBare, remoteBare)
		if _, initErr := s.Runner.RunSSH(node, initBareCmd); initErr != nil {
			return fmt.Errorf("failed to initialize remote bare repo: %w", initErr)
		}
	}

	// 2. 本地执行 git push 推入远端 Bare 仓库 (仅传输增量 Packfile)
	pushRemoteURL := fmt.Sprintf("ssh://%s/%s", node, remoteBare)
	pushArgs := []string{"push", pushRemoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s:%s...\n", branch, node, remoteBare)
	}

	if _, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...); pushErr != nil {
		return fmt.Errorf("git push failed: %w", pushErr)
	}

	if opts.NoCheckout {
		if !s.Runner.Quiet {
			fmt.Println("ℹ️  --no-checkout specified: skipped remote workspace update.")
		}
		return nil
	}

	// 3. 探测远端工作区是否存在
	checkWorkDirCmd := fmt.Sprintf("test -d %s", remoteWorkDir)
	_, workDirErr := s.Runner.RunSSH(node, checkWorkDirCmd)
	if workDirErr != nil {
		// 远端工作区不存在：冷启动自动 clone
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace not found. Automatically cloning to %s...\n", remoteWorkDir)
		}
		cloneCmd := fmt.Sprintf("mkdir -p $(dirname %s) && git clone -b %s %s %s", remoteWorkDir, branch, remoteBare, remoteWorkDir)
		if _, cloneErr := s.Runner.RunSSH(node, cloneCmd); cloneErr != nil {
			return fmt.Errorf("failed to clone remote workspace: %w", cloneErr)
		}
		if !s.Runner.Quiet {
			fmt.Printf("✅ Remote workspace successfully cloned to %s on %s.\n", remoteWorkDir, node)
		}
		return nil
	}

	// 4. 远端工作区存在：执行 Dirty 树检测 (决策 2 - 选项 A：最安全保守保护)
	dirtyCheckCmd := fmt.Sprintf("cd %s && git status --porcelain", remoteWorkDir)
	statusRes, err := s.Runner.RunSSH(node, dirtyCheckCmd)
	if err == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
		fmt.Printf("\n⚠️  [DIRTY TREE PROTECTION] Remote workspace at %s on %s has uncommitted changes:\n", remoteWorkDir, node)
		lines := strings.Split(strings.TrimSpace(statusRes.Stdout), "\n")
		for _, line := range lines {
			fmt.Printf("   %s\n", line)
		}
		fmt.Println("\n💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Workspace update was aborted to prevent overwriting your remote uncommitted work.")
		return nil
	}

	// 5. 远端工作区 Clean：触发远端本地 fast-forward pull
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote workspace at %s...\n", remoteWorkDir)
	}

	pullRemoteCmd := fmt.Sprintf("cd %s && git checkout %s && git pull %s %s", remoteWorkDir, branch, remoteBare, branch)
	pullRes, pullErr := s.Runner.RunSSH(node, pullRemoteCmd)
	if pullErr != nil {
		return fmt.Errorf("failed to update remote workspace (possible conflicts):\n%s\n%w", pullRes.Stderr, pullErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Successfully synchronized workspace to %s on %s.\n", remoteWorkDir, node)
	}

	return nil
}

// Pull 从远端拉取已提交的变更并合并入本地镜像目录
func (s *Syncer) Pull(node string, opts PullOptions) error {
	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	fetchURL := fmt.Sprintf("ssh://%s/%s", node, remoteBare)

	if !s.Runner.Quiet {
		fmt.Printf("📥 Fetching latest commits from %s:%s (branch: %s)...\n", node, remoteBare, branch)
	}

	// 1. 本地拉取 FETCH_HEAD
	fetchArgs := []string{"fetch", fetchURL, branch}
	if _, fetchErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", fetchArgs...); fetchErr != nil {
		return fmt.Errorf("git fetch from %s failed: %w", node, fetchErr)
	}

	// 2. 本地合并
	var mergeArgs []string
	if opts.Rebase {
		mergeArgs = []string{"rebase", "FETCH_HEAD"}
	} else {
		mergeArgs = []string{"merge", "FETCH_HEAD"}
	}

	if !s.Runner.Quiet {
		fmt.Printf("🔄 Merging into local branch %q...\n", branch)
	}

	if mergeRes, mergeErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", mergeArgs...); mergeErr != nil {
		return fmt.Errorf("failed to merge incoming commits from %s into local workspace:\n%s\n%w", node, mergeRes.Stderr, mergeErr)
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Local workspace successfully updated from %s.\n", node)
	}

	return nil
}
