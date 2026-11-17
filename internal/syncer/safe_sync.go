package syncer

import (
	"fmt"

	"agents_management/internal/compare"
	"agents_management/internal/ui"
)

// SafeSyncOptions 定义双向安全同步选项
type SafeSyncOptions struct {
	Branch string
	DryRun bool
}

// SyncAction 定义经过安全评估后允许执行的动作
type SyncAction string

const (
	SyncActionNone     SyncAction = "none"
	SyncActionPull     SyncAction = "pull"
	SyncActionPush     SyncAction = "push"
	SyncActionColdPush SyncAction = "cold_push"
)

// EvaluateSyncDecision 针对对比报告做出决策：
// 存在任何安全隐患（分叉、脏树、分支不匹配等）时严格拦截并返回错误；
// 在安全且无冲突的前提下，返回应执行的动作 (pull / push / none / cold_push) 以及同步分支。
func EvaluateSyncDecision(res *compare.NodeCompareResult, requestedBranch string) (SyncAction, string, error) {
	node := res.Node

	// 1. 冷启动场景 (远端工作区尚未建立)
	if !res.WorkspaceExists {
		if res.Git != nil && !res.Git.Local.IsClean {
			fmt.Printf("\n⚠️  [LOCAL DIRTY WORKING TREE] Local workspace has uncommitted changes:\n")
			for _, f := range res.Git.Local.ModifiedFiles {
				fmt.Printf("   %s\n", f)
			}
			fmt.Println("\n   Sync aborted: Cannot cold-start sync to remote while local workspace is dirty.")
			fmt.Println("   Please commit or stash your changes first.")
			return "", "", fmt.Errorf("sync aborted due to local uncommitted changes")
		}

		branch := requestedBranch
		if branch == "" && res.Git != nil {
			branch = res.Git.Local.Branch
		}
		return SyncActionColdPush, branch, nil
	}

	if res.Git == nil {
		return "", "", fmt.Errorf("unable to compare Git repository state with %s: %s", node, res.ErrorMessage)
	}

	// 2. 校验指定分支与本地当前检出分支
	if requestedBranch != "" && requestedBranch != res.Git.Local.Branch {
		return "", "", fmt.Errorf("specified branch %q does not match current local branch %q", requestedBranch, res.Git.Local.Branch)
	}
	branch := res.Git.Local.Branch

	// 3. 分支一致性检查 (Branch Mismatch Protection)
	if !res.Git.BranchMatch {
		fmt.Printf("\n⚠️  [BRANCH MISMATCH] Current local branch is %q, but remote branch on %s is %q.\n",
			ui.BoldYellow(res.Git.Local.Branch), ui.BoldCyan(node), ui.BoldYellow(res.Git.Remote.Branch))
		fmt.Println("   Sync aborted to prevent cross-branch collision.")
		fmt.Println("   Please checkout the same branch on both sides before syncing.")
		return "", "", fmt.Errorf("sync aborted due to branch mismatch (%s vs %s)", res.Git.Local.Branch, res.Git.Remote.Branch)
	}

	// 4. 本地未提交变更检查 (Local Dirty Tree Protection)
	if !res.Git.Local.IsClean {
		fmt.Printf("\n⚠️  [LOCAL DIRTY WORKING TREE] Local workspace has uncommitted changes (%d file(s)):\n", len(res.Git.Local.ModifiedFiles))
		for _, f := range res.Git.Local.ModifiedFiles {
			fmt.Printf("   %s\n", f)
		}
		fmt.Println("\n   Sync aborted to prevent merge conflicts or accidental overwrite.")
		fmt.Println("   Please commit ('git commit'), stash, or evacuate your local changes before syncing.")
		return "", "", fmt.Errorf("sync aborted due to local uncommitted changes")
	}

	// 5. 远端未提交变更检查 (Remote Dirty Tree Protection)
	if !res.Git.Remote.IsClean {
		fmt.Printf("\n⚠️  [REMOTE DIRTY WORKING TREE] Remote workspace on %s has uncommitted changes (%d file(s)):\n", ui.BoldCyan(node), len(res.Git.Remote.ModifiedFiles))
		for _, f := range res.Git.Remote.ModifiedFiles {
			fmt.Printf("   %s\n", f)
		}
		fmt.Println("\n   Sync aborted to prevent overwriting uncommitted work on remote node.")
		fmt.Printf("   Please commit or stash changes on %s before syncing.\n", node)
		return "", "", fmt.Errorf("sync aborted due to remote uncommitted changes on %s", node)
	}

	// 6. 分叉检测 (Divergence Protection - 绝对安全防线)
	if res.Git.CommitStatus == "diverged" || (res.Git.AheadCount > 0 && res.Git.BehindCount > 0) {
		fmt.Printf("\n🚨 [BRANCH DIVERGENCE DETECTED] Branches have diverged between local and %s:\n", ui.BoldCyan(node))
		fmt.Printf("   Local has +%d commit(s), and Remote has +%d commit(s).\n", res.Git.AheadCount, res.Git.BehindCount)
		fmt.Printf("   %s\n\n", res.Git.Summary)
		fmt.Println("   Sync aborted: Automatic sync is disabled when branches have diverged to avoid merge conflicts.")
		fmt.Printf("💡 Recommended action: Run 'am git compare %s' to review the divergence, then manually pull or rebase.\n", node)
		return "", "", fmt.Errorf("sync aborted: branches have diverged (local ahead %d, behind %d)", res.Git.AheadCount, res.Git.BehindCount)
	}

	// 7. 双方已处于完全同步状态
	if res.Git.CommitStatus == "in_sync" || (res.Git.AheadCount == 0 && res.Git.BehindCount == 0) {
		return SyncActionNone, branch, nil
	}

	// 8. 本地落后远端 (Ahead == 0, Behind > 0): 允许安全执行 fast-forward pull
	if res.Git.BehindCount > 0 && res.Git.AheadCount == 0 {
		return SyncActionPull, branch, nil
	}

	// 9. 本地领先远端 (Ahead > 0, Behind == 0): 允许安全执行 push
	if res.Git.AheadCount > 0 && res.Git.BehindCount == 0 {
		return SyncActionPush, branch, nil
	}

	return "", "", fmt.Errorf("unable to determine safe synchronization path with %s (commit_status: %s)", node, res.Git.CommitStatus)
}

// SafeSync 在确保无分叉、无冲突、两端干净的前提下执行安全同步 (先 pull 再 push)
func (s *Syncer) SafeSync(node string, comp *compare.Comparator, opts SafeSyncOptions) error {
	if !s.WS.IsGitRepo {
		return fmt.Errorf("workspace %q is not a Git repository", s.WS.RepoRoot)
	}

	if !s.Runner.Quiet {
		fmt.Printf("🔍 Checking sync status with counterpart node %s...\n", ui.BoldCyan(node))
	}

	// 1. 探测本地与远端完整比对状态
	res := comp.CompareNode(node)
	if res.ErrorMessage != "" && res.WorkspaceExists {
		return fmt.Errorf("pre-flight check failed on node %s: %s", node, res.ErrorMessage)
	}

	action, branch, err := EvaluateSyncDecision(res, opts.Branch)
	if err != nil {
		return err
	}

	switch action {
	case SyncActionNone:
		if !s.Runner.Quiet && res.Git != nil {
			commitDesc := res.Git.Local.HeadCommitShort
			if commitDesc == "" {
				commitDesc = res.Git.Local.HeadCommitHash
			}
			if len(commitDesc) > 8 {
				commitDesc = commitDesc[:8]
			}
			msg := res.Git.Local.HeadCommitMsg
			if msg != "" {
				commitDesc += fmt.Sprintf(" (%s)", msg)
			}
			fmt.Printf("✨ Already in sync! Local and %s are both at commit %s.\n",
				ui.BoldCyan(node), ui.BoldGreen(commitDesc))
		}
		return nil

	case SyncActionColdPush:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Remote workspace does not exist at %s on %s.\n   Would cold-start initialize remote workspace via push.\n", res.RemotePath, node)
			return nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace does not exist at %s on %s.\n   Initializing remote workspace via cold-start push...\n", res.RemotePath, node)
		}
		return s.Push(node, PushOptions{Branch: branch})

	case SyncActionPull:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Local is behind %s by %d commit(s).\n   Would fast-forward pull updates from %s.\n",
				node, res.Git.BehindCount, node)
			return nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📥 Local is behind %s by %d commit(s). Pulling updates...\n", ui.BoldCyan(node), res.Git.BehindCount)
		}
		if err := s.Pull(node, PullOptions{Branch: branch}); err != nil {
			return fmt.Errorf("failed to pull updates from %s: %w", node, err)
		}
		if !s.Runner.Quiet {
			fmt.Printf("🎉 Sync complete: Local workspace is now up to date with %s.\n", ui.BoldCyan(node))
		}
		return nil

	case SyncActionPush:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Local is ahead of %s by %d commit(s).\n   Would push %d commit(s) to %s.\n",
				node, res.Git.AheadCount, res.Git.AheadCount, node)
			return nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📤 Local is ahead of %s by %d commit(s). Pushing updates...\n", ui.BoldCyan(node), res.Git.AheadCount)
		}
		if err := s.Push(node, PushOptions{Branch: branch}); err != nil {
			return fmt.Errorf("failed to push updates to %s: %w", node, err)
		}
		if !s.Runner.Quiet {
			fmt.Printf("🎉 Sync complete: Remote workspace on %s is now up to date with local workspace.\n", ui.BoldCyan(node))
		}
		return nil
	}

	return nil
}
