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

// SafeSyncOptions configures safe bidirectional synchronization.
type SafeSyncOptions struct {
	Branch string
	DryRun bool
	Quiet  bool // Suppress preflight messages during watch heartbeats to avoid flooding the terminal.
}

// SyncAction identifies an operation allowed by the safety checks.
type SyncAction string

const (
	SyncActionNone     SyncAction = "none"
	SyncActionPull     SyncAction = "pull"
	SyncActionPush     SyncAction = "push"
	SyncActionColdPush SyncAction = "cold_push"
)

// EvaluateSyncDecision chooses an action from a comparison report.
// Reject divergence, dirty trees, branch mismatches, and other unsafe states.
// Otherwise return the allowed action and branch: pull, push, none, or cold_push.
func EvaluateSyncDecision(res *compare.NodeCompareResult, requestedBranch string) (SyncAction, string, error) {
	node := res.Node

	// 1. Cold start: the remote workspace does not yet exist.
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

	// 2. Check an explicitly requested branch against the local checkout.
	if requestedBranch != "" && requestedBranch != res.Git.Local.Branch {
		return "", "", fmt.Errorf("specified branch %q does not match current local branch %q", requestedBranch, res.Git.Local.Branch)
	}
	branch := res.Git.Local.Branch

	// 3. Protect against mismatched branch names.
	if !res.Git.BranchMatch {
		return "", "", fmt.Errorf("branch mismatch (local %q vs %s %q)", res.Git.Local.Branch, node, res.Git.Remote.Branch)
	}

	// 4. Protect local uncommitted changes.
	if !res.Git.Local.IsClean {
		return "", "", fmt.Errorf("local uncommitted changes (%d file(s)), sync paused", len(res.Git.Local.ModifiedFiles))
	}

	// 5. Protect remote uncommitted changes.
	if !res.Git.Remote.IsClean {
		return "", "", fmt.Errorf("remote uncommitted changes on %s (%d file(s)), sync paused", node, len(res.Git.Remote.ModifiedFiles))
	}

	// 6. Reject diverged history.
	if res.Git.CommitStatus == "diverged" || (res.Git.AheadCount > 0 && res.Git.BehindCount > 0) {
		return "", "", fmt.Errorf("branches have diverged with %s (local ahead %d, behind %d), automatic sync disabled", node, res.Git.AheadCount, res.Git.BehindCount)
	}

	// 7. Both sides are already synchronized.
	if res.Git.CommitStatus == "in_sync" || (res.Git.AheadCount == 0 && res.Git.BehindCount == 0) {
		return SyncActionNone, branch, nil
	}

	// 8. Local is behind: allow a fast-forward pull.
	if res.Git.BehindCount > 0 && res.Git.AheadCount == 0 {
		return SyncActionPull, branch, nil
	}

	// 9. Local is ahead: allow a push.
	if res.Git.AheadCount > 0 && res.Git.BehindCount == 0 {
		return SyncActionPush, branch, nil
	}

	return "", "", fmt.Errorf("unable to determine safe synchronization path with %s (commit_status: %s)", node, res.Git.CommitStatus)
}

// SafeSync synchronizes clean, compatible workspaces without divergence or conflicts.
func (s *Syncer) SafeSync(node string, comp *compare.Comparator, opts SafeSyncOptions) error {
	_, err := s.SafeSyncDetailed(node, comp, opts)
	return err
}

// SafeSyncDetailed performs safe synchronization and returns the action taken.
func (s *Syncer) SafeSyncDetailed(node string, comp *compare.Comparator, opts SafeSyncOptions) (SyncAction, error) {
	if !s.WS.IsGitRepo {
		return "", fmt.Errorf("workspace %q is not a Git repository", s.WS.RepoRoot)
	}

	cleanupSSH := s.Runner.EnsureControlMaster(node)
	defer cleanupSSH()

	if !s.Runner.Quiet && !opts.Quiet {
		fmt.Printf("🔍 Checking sync status with counterpart node %s...\n", ui.BoldCyan(node))
	}

	// 1. Collect the full local and remote comparison.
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

// WatchSyncOptions configures periodic synchronization.
type WatchSyncOptions struct {
	Interval       time.Duration // Polling interval, defaulting to 30 seconds.
	Timeout        time.Duration // Overall watch timeout, defaulting to two hours; unlimited when NoTimeout is true.
	NoTimeout      bool          // Disable the timeout (--timeout 0).
	Branch         string        // Branch to synchronize; use the current branch when empty.
	DryRun         bool          // Preview changes only.
	UntrackedPaths []string      // Also synchronize these untracked-file paths bidirectionally when non-empty.
	IgnoredPaths   []string      // Also synchronize these ignored-file paths bidirectionally when non-empty.
	Proto          string        // rsync / tar
	MaxSize        string
	SkipLarge      bool
	Force          bool
}

// WatchSync polls for updates with connection reuse and graceful shutdown.
func (s *Syncer) WatchSync(node string, comp *compare.Comparator, opts WatchSyncOptions) error {
	if !s.WS.IsGitRepo {
		return fmt.Errorf("workspace %q is not a Git repository", s.WS.RepoRoot)
	}

	interval := opts.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}

	// Reuse an SSH ControlMaster connection to avoid a new handshake on every heartbeat.
	socketPath := fmt.Sprintf("/tmp/am-ssh-watch-%d.sock", os.Getpid())
	s.Runner.ControlPath = socketPath
	defer s.Runner.CloseControlMaster(node)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	// Enable single-key input for immediate refresh and restore the terminal on exit.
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

	// Run a synchronization check immediately at startup.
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

// formatRelativeTime formats Unix seconds as a compact Git-style relative time.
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

// enableRawKeyInput enables noncanonical cbreak input for single-key refresh shortcuts.
// Return terminal cleanup, falling back to ordinary input if stdin is not a terminal or setup fails.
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

	// cbreak reads keys without Enter; disable echo while retaining Ctrl+C signal handling.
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
