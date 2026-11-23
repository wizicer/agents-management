package syncer

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"agents_management/internal/compare"
	"agents_management/internal/file"
	"agents_management/internal/ui"
	"agents_management/internal/untracked"
)

// SafeSyncOptions 定义双向安全同步选项
type SafeSyncOptions struct {
	Branch string
	DryRun bool
	Quiet  bool // 静默 pre-flight 检查提示 (用于 watch 循环心跳，避免终端刷屏)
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
			return "", "", fmt.Errorf("local uncommitted changes (%d file(s)), cannot cold-start sync", len(res.Git.Local.ModifiedFiles))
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
		return "", "", fmt.Errorf("branch mismatch (local %q vs %s %q)", res.Git.Local.Branch, node, res.Git.Remote.Branch)
	}

	// 4. 本地未提交变更检查 (Local Dirty Tree Protection)
	if !res.Git.Local.IsClean {
		return "", "", fmt.Errorf("local uncommitted changes (%d file(s)), sync paused", len(res.Git.Local.ModifiedFiles))
	}

	// 5. 远端未提交变更检查 (Remote Dirty Tree Protection)
	if !res.Git.Remote.IsClean {
		return "", "", fmt.Errorf("remote uncommitted changes on %s (%d file(s)), sync paused", node, len(res.Git.Remote.ModifiedFiles))
	}

	// 6. 分叉检测 (Divergence Protection - 绝对安全防线)
	if res.Git.CommitStatus == "diverged" || (res.Git.AheadCount > 0 && res.Git.BehindCount > 0) {
		return "", "", fmt.Errorf("branches have diverged with %s (local ahead %d, behind %d), automatic sync disabled", node, res.Git.AheadCount, res.Git.BehindCount)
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
	_, err := s.SafeSyncDetailed(node, comp, opts)
	return err
}

// SafeSyncDetailed 在确保无分叉、无冲突、两端干净的前提下执行安全同步并返回实际执行的动作
func (s *Syncer) SafeSyncDetailed(node string, comp *compare.Comparator, opts SafeSyncOptions) (SyncAction, error) {
	if !s.WS.IsGitRepo {
		return "", fmt.Errorf("workspace %q is not a Git repository", s.WS.RepoRoot)
	}

	cleanupSSH := s.Runner.EnsureControlMaster(node)
	defer cleanupSSH()

	if !s.Runner.Quiet && !opts.Quiet {
		fmt.Printf("🔍 Checking sync status with counterpart node %s...\n", ui.BoldCyan(node))
	}

	// 1. 探测本地与远端完整比对状态
	res := comp.CompareNode(node)
	if res.ErrorMessage != "" && res.WorkspaceExists {
		return "", fmt.Errorf("pre-flight check failed on node %s: %s", node, res.ErrorMessage)
	}

	action, branch, err := EvaluateSyncDecision(res, opts.Branch)
	if err != nil {
		return "", err
	}

	switch action {
	case SyncActionNone:
		if !s.Runner.Quiet && res.Git != nil {
			commitDesc := res.Git.Local.HeadCommitShort
			if commitDesc == "" {
				commitDesc = res.Git.Local.HeadCommitHash
			}
			if len(commitDesc) > 7 {
				commitDesc = commitDesc[:7]
			}
			relTime := formatRelativeTime(res.Git.Local.HeadCommitTime)
			if relTime != "" {
				fmt.Printf("✨ Already in sync! Local and %s are both at commit %s (%s).\n",
					ui.BoldCyan(node), ui.BoldGreen(commitDesc), relTime)
			} else {
				fmt.Printf("✨ Already in sync! Local and %s are both at commit %s.\n",
					ui.BoldCyan(node), ui.BoldGreen(commitDesc))
			}
		}
		return SyncActionNone, nil

	case SyncActionColdPush:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Remote workspace does not exist at %s on %s.\n   Would cold-start initialize remote workspace via push.\n", res.RemotePath, node)
			return SyncActionColdPush, nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace does not exist at %s on %s.\n   Initializing remote workspace via cold-start push...\n", res.RemotePath, node)
		}
		if err := s.Push(node, PushOptions{Branch: branch}); err != nil {
			return SyncActionColdPush, err
		}
		return SyncActionColdPush, nil

	case SyncActionPull:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Local is behind %s by %d commit(s).\n   Would fast-forward pull updates from %s.\n",
				node, res.Git.BehindCount, node)
			return SyncActionPull, nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📥 Local is behind %s by %d commit(s). Pulling updates...\n", ui.BoldCyan(node), res.Git.BehindCount)
		}
		if err := s.Pull(node, PullOptions{Branch: branch}); err != nil {
			return SyncActionPull, fmt.Errorf("failed to pull updates from %s: %w", node, err)
		}
		if !s.Runner.Quiet {
			fmt.Printf("🎉 Sync complete: Local workspace is now up to date with %s.\n", ui.BoldCyan(node))
		}
		return SyncActionPull, nil

	case SyncActionPush:
		if opts.DryRun {
			fmt.Printf("🔍 [DRY RUN] Local is ahead of %s by %d commit(s).\n   Would push %d commit(s) to %s.\n",
				node, res.Git.AheadCount, res.Git.AheadCount, node)
			return SyncActionPush, nil
		}
		if !s.Runner.Quiet {
			fmt.Printf("📤 Local is ahead of %s by %d commit(s). Pushing updates...\n", ui.BoldCyan(node), res.Git.AheadCount)
		}
		if err := s.Push(node, PushOptions{Branch: branch}); err != nil {
			return SyncActionPush, fmt.Errorf("failed to push updates to %s: %w", node, err)
		}
		if !s.Runner.Quiet {
			fmt.Printf("🎉 Sync complete: Remote workspace on %s is now up to date with local workspace.\n", ui.BoldCyan(node))
		}
		return SyncActionPush, nil
	}

	return SyncActionNone, nil
}

// WatchSyncOptions 保存定时轮询自动同步的选项
type WatchSyncOptions struct {
	Interval       time.Duration // 轮询周期 (默认 30s)
	Timeout        time.Duration // 监控总超时 (默认 2h，NoTimeout=true 时无限)
	NoTimeout      bool          // 是否禁用超时 (--timeout 0)
	Branch         string        // 同步分支 (空则为当前活动分支)
	DryRun         bool          // 仅预览变更
	UntrackedPaths []string      // 若非空，同时双向同步指定路径的 untracked 文件
	IgnoredPaths   []string      // 若非空，同时双向同步指定路径的 ignored 文件
	Proto          string        // rsync / tar
	MaxSize        string
	SkipLarge      bool
	Force          bool
}

// WatchSync 启动定时轮询同步监控循环，按指定间隔检测更新并高效自动同步 (支持优雅退出与连接复用)
func (s *Syncer) WatchSync(node string, comp *compare.Comparator, opts WatchSyncOptions) error {
	if !s.WS.IsGitRepo {
		return fmt.Errorf("workspace %q is not a Git repository", s.WS.RepoRoot)
	}

	interval := opts.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}

	// 启用 SSH ControlMaster 连接复用，避免每次心跳反复建立 SSH 握手开销
	socketPath := fmt.Sprintf("/tmp/am-ssh-watch-%d.sock", os.Getpid())
	s.Runner.ControlPath = socketPath
	defer s.Runner.CloseControlMaster(node)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	// 开启终端单键读取模式，支持 'r'/'R' 快捷键立即刷新，退出时自动恢复终端
	cleanupTerm := enableRawKeyInput()
	defer cleanupTerm()

	triggerChan := make(chan string, 1)
	adjustChan := make(chan time.Duration, 4)
	go func() {
		buf := make([]byte, 16)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				return
			}
			for i := 0; i < n; i++ {
				ch := buf[i]
				switch ch {
				case 'r', 'R':
					select {
					case triggerChan <- "key 'r'":
					default:
					}
				case 'e', 'E':
					select {
					case adjustChan <- WatchTimeoutStep:
					default:
					}
				case 'd', 'D':
					select {
					case adjustChan <- -WatchTimeoutStep:
					default:
					}
				case '\r', '\n':
					select {
					case triggerChan <- "Enter":
					default:
					}
				case 'q', 'Q', 3: // 3: Ctrl+C
					sigChan <- os.Interrupt
					return
				}
			}
		}
	}()

	dlState := newWatchDeadlineState(time.Now(), opts.Timeout, opts.NoTimeout)
	if !s.Runner.Quiet {
		timeoutLabel := "unlimited"
		if !dlState.unlimited {
			timeoutLabel = formatWatchDuration(dlState.remaining(time.Now()))
		}
		fmt.Printf("👀 Watching for updates between local and %s (every %v, timeout: %s)...\n", ui.BoldCyan(node), interval, timeoutLabel)
		fmt.Println("   Press 'r' to refresh, 'e'/'d' to +30m/-30m timeout, 'q' or Ctrl+C to stop.")
	}

	runCycle := func(quiet bool) (SyncAction, error) {
		action, err := s.SafeSyncDetailed(node, comp, SafeSyncOptions{Branch: opts.Branch, DryRun: opts.DryRun, Quiet: quiet})
		if err != nil {
			return action, err
		}

		if len(opts.UntrackedPaths) > 0 {
			uMgr := untracked.New(s.Runner, s.WS)
			_ = uMgr.Sync(untracked.SyncOptions{
				Direction: "push",
				Node:      node,
				Paths:     opts.UntrackedPaths,
				Proto:     opts.Proto,
				MaxSize:   opts.MaxSize,
				SkipLarge: opts.SkipLarge,
				Force:     opts.Force,
				DryRun:    opts.DryRun,
			})
			_ = uMgr.Sync(untracked.SyncOptions{
				Direction: "pull",
				Node:      node,
				Paths:     opts.UntrackedPaths,
				Proto:     opts.Proto,
				MaxSize:   opts.MaxSize,
				SkipLarge: opts.SkipLarge,
				Force:     opts.Force,
				DryRun:    opts.DryRun,
			})
		}

		if len(opts.IgnoredPaths) > 0 {
			fMgr := file.New(s.Runner, s.WS)
			_ = fMgr.Sync(file.SyncOptions{
				Direction: "push",
				Node:      node,
				Paths:     opts.IgnoredPaths,
				Proto:     opts.Proto,
				MaxSize:   opts.MaxSize,
				SkipLarge: opts.SkipLarge,
				Force:     opts.Force,
				DryRun:    opts.DryRun,
			})
			_ = fMgr.Sync(file.SyncOptions{
				Direction: "pull",
				Node:      node,
				Paths:     opts.IgnoredPaths,
				Proto:     opts.Proto,
				MaxSize:   opts.MaxSize,
				SkipLarge: opts.SkipLarge,
				Force:     opts.Force,
				DryRun:    opts.DryRun,
			})
		}

		return action, nil
	}

	// 启动时立即执行一次同步检查
	nowStr := time.Now().Format("15:04:05")
	action, err := runCycle(false)
	if err != nil {
		fmt.Printf("[%s] ⚠️  %v\n", nowStr, err)
	} else if action != SyncActionNone {
		fmt.Printf("[%s] ✨ Initial sync completed (%s).\n", nowStr, action)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var deadlineTimer *time.Timer
	var warnTimer *time.Timer
	var deadlineCh <-chan time.Time
	var warnCh <-chan time.Time

	syncTimers := func() {
		if deadlineTimer != nil {
			deadlineTimer.Stop()
			deadlineTimer = nil
			deadlineCh = nil
		}
		if warnTimer != nil {
			warnTimer.Stop()
			warnTimer = nil
			warnCh = nil
		}
		if dlState.unlimited {
			return
		}
		now := time.Now()
		rem := dlState.remaining(now)
		deadlineTimer = time.NewTimer(rem)
		deadlineCh = deadlineTimer.C
		if !dlState.warned30m && rem > WatchTimeoutWarnWindow {
			warnTimer = time.NewTimer(rem - WatchTimeoutWarnWindow)
			warnCh = warnTimer.C
		}
	}
	syncTimers()
	defer func() {
		if deadlineTimer != nil {
			deadlineTimer.Stop()
		}
		if warnTimer != nil {
			warnTimer.Stop()
		}
	}()

	for {
		select {
		case <-sigChan:
			fmt.Println("\n👋 Stopping sync watch.")
			return nil
		case <-deadlineCh:
			fmt.Printf("\n[%s] ⏰ Watch timeout reached. Stopping sync watch.\n", time.Now().Format("15:04:05"))
			return nil
		case <-warnCh:
			if warn, rem := dlState.shouldWarn30m(time.Now()); warn {
				fmt.Printf("[%s] ⏰ Watch timeout in %s (press 'e' to extend +30m, 'd' to reduce -30m).\n",
					time.Now().Format("15:04:05"), ui.Yellow(formatWatchDuration(rem)))
			}
		case delta := <-adjustChan:
			now := time.Now()
			ts := now.Format("15:04:05")
			if dlState.unlimited {
				fmt.Printf("[%s] ℹ️  Watch timeout is unlimited (set '--timeout <minutes>' to enable countdown).\n", ts)
				continue
			}
			expired, rem := dlState.adjust(now, delta)
			sign := "+30m"
			if delta < 0 {
				sign = "-30m"
			}
			if expired {
				fmt.Printf("\n[%s] ⏰ Timeout adjusted (%s) -> expired. Stopping sync watch.\n", ts, sign)
				return nil
			}
			syncTimers()
			fmt.Printf("[%s] ⏱️  Watch timeout adjusted (%s, remaining: %s)\n", ts, sign, ui.Cyan(formatWatchDuration(rem)))
		case t := <-ticker.C:
			ts := t.Format("15:04:05")
			if warn, rem := dlState.shouldWarn30m(t); warn {
				fmt.Printf("[%s] ⏰ Watch timeout in %s (press 'e' to extend +30m, 'd' to reduce -30m).\n",
					ts, ui.Yellow(formatWatchDuration(rem)))
			}
			action, err := runCycle(true)
			if err != nil {
				fmt.Printf("[%s] ⚠️  %v\n", ts, err)
			} else if action != SyncActionNone {
				fmt.Printf("[%s] ✨ Auto-sync completed (%s).\n", ts, action)
			}
		case reason := <-triggerChan:
			ticker.Reset(interval)
			nowStr := time.Now().Format("15:04:05")
			fmt.Printf("[%s] 🔄 Refresh triggered (%s)...\n", nowStr, reason)
			action, err := runCycle(false)
			if err != nil {
				fmt.Printf("[%s] ⚠️  %v\n", nowStr, err)
			} else if action != SyncActionNone {
				fmt.Printf("[%s] ✨ Sync completed (%s).\n", nowStr, action)
			}
		}
	}
}

// formatRelativeTime 将 Unix 秒级时间戳转换为类似 Git 的简短相对时间 (如 "5 minutes ago", "2 hours ago")
func formatRelativeTime(epochSec int64) string {
	if epochSec <= 0 {
		return ""
	}
	now := time.Now().Unix()
	diff := now - epochSec
	if diff < 0 {
		return "just now"
	}
	switch {
	case diff < 10:
		return "just now"
	case diff < 60:
		return fmt.Sprintf("%d seconds ago", diff)
	case diff < 120:
		return "1 minute ago"
	case diff < 3600:
		return fmt.Sprintf("%d minutes ago", diff/60)
	case diff < 7200:
		return "1 hour ago"
	case diff < 86400:
		return fmt.Sprintf("%d hours ago", diff/3600)
	case diff < 172800:
		return "yesterday"
	case diff < 86400*7:
		return fmt.Sprintf("%d days ago", diff/86400)
	case diff < 86400*14:
		return "1 week ago"
	case diff < 86400*30:
		return fmt.Sprintf("%d weeks ago", diff/(86400*7))
	case diff < 86400*60:
		return "1 month ago"
	case diff < 86400*365:
		return fmt.Sprintf("%d months ago", diff/(86400*30))
	case diff < 86400*365*2:
		return "1 year ago"
	default:
		return fmt.Sprintf("%d years ago", diff/(86400*365))
	}
}

// enableRawKeyInput 尝试将终端设置为 cbreak 非规范输入模式，以便单键捕获 'r'/'R'。
// 返回恢复终端状态的 cleanup 函数。如果 stdin 不是终端或设置失败，则安全降级为普通输入。
func enableRawKeyInput() func() {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		return func() {}
	}

	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	out, err := cmdGet.Output()
	if err != nil {
		return func() {}
	}
	savedState := strings.TrimSpace(string(out))
	if savedState == "" {
		return func() {}
	}

	// cbreak 模式让单个按键无需回车即刻传入，-echo 禁止回显按键字符，但保留 Ctrl+C (SIGINT) 终端控制信号
	cmdSet := exec.Command("stty", "cbreak", "-echo")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return func() {}
	}

	return func() {
		args := strings.Fields(savedState)
		if len(args) > 0 {
			cmdRestore := exec.Command("stty", args...)
			cmdRestore.Stdin = os.Stdin
			_ = cmdRestore.Run()
		}
	}
}
