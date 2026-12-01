package move

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agents_management/internal/archive"
	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/shelf"
	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

// Options configures am move.
type Options struct {
	Target string   // Destination relative to Works, relative to the current directory, or absolute.
	Nodes  []string // Optional node subset; include all associated nodes when empty.
	Force  bool     // --force allows moving local and online copies when associated nodes are offline.
	DryRun bool     // --dry-run previews the plan without moving files.
	Yes    bool     // --yes skips interactive confirmation.
}

type remoteNodePlan struct {
	Node          string
	Env           *runner.NodeEnv
	Online        bool
	OfflineErr    error
	HasOldWT      bool
	HasNewWT      bool
	HasOldBare    bool
	HasNewBare    bool
	CaseOnlyEqual bool
}

type rollbackAction struct {
	Node      string
	IsWindows bool
	Src       string
	Dst       string
	CaseOnly  bool
}

// ResolveTargetRelPath normalizes a destination into a POSIX path relative to the Works root.
func ResolveTargetRelPath(worksRoot, currentRepoRoot, rawTarget string) (string, error) {
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return "", fmt.Errorf("target path cannot be empty")
	}

	cleanWorks := filepath.Clean(worksRoot)
	if realWorks, err := filepath.EvalSymlinks(cleanWorks); err == nil {
		cleanWorks = realWorks
	}

	var absTarget string
	switch {
	case filepath.IsAbs(trimmed):
		absTarget = filepath.Clean(trimmed)
	case trimmed == "." || trimmed == ".." ||
		strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") ||
		strings.HasPrefix(trimmed, ".\\") || strings.HasPrefix(trimmed, "..\\"):
		absTarget = filepath.Clean(filepath.Join(currentRepoRoot, trimmed))
	default:
		absTarget = filepath.Clean(filepath.Join(cleanWorks, filepath.FromSlash(trimmed)))
	}

	rel, err := filepath.Rel(cleanWorks, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("target path %q must stay inside Works root %q", rawTarget, cleanWorks)
	}

	return filepath.ToSlash(rel), nil
}

// Execute relocates a workspace across machines.
func Execute(r *runner.Runner, cfg *config.Manager, ws *workspace.Info, opts Options) error {
	worksRoot, err := workspace.GetWorksRoot()
	if err != nil {
		return err
	}
	if realWorks, err := filepath.EvalSymlinks(worksRoot); err == nil {
		worksRoot = realWorks
	}

	oldRel := filepath.ToSlash(ws.RelPath)
	newRel, err := ResolveTargetRelPath(worksRoot, ws.RepoRoot, opts.Target)
	if err != nil {
		return err
	}
	if oldRel == newRel {
		return fmt.Errorf("source and target paths are identical (%q)", oldRel)
	}
	if strings.HasPrefix(newRel+"/", oldRel+"/") {
		return fmt.Errorf("cannot move workspace %q into a subdirectory of itself (%q)", oldRel, newRel)
	}
	if strings.HasPrefix(oldRel+"/", newRel+"/") {
		return fmt.Errorf("cannot move workspace %q into an ancestor directory of itself (%q)", oldRel, newRel)
	}

	oldLocalPath := ws.RepoRoot
	newLocalPath := filepath.Join(worksRoot, filepath.FromSlash(newRel))
	caseOnly := strings.EqualFold(oldRel, newRel)

	// 1. Check for a local destination collision.
	if !caseOnly {
		if _, err := os.Stat(newLocalPath); err == nil {
			return fmt.Errorf("target local directory already exists: %s", newLocalPath)
		}
	}

	// 2. Resolve the associated counterpart nodes.
	targetNodes := opts.Nodes
	if len(targetNodes) == 0 {
		nodes, err := cfg.GetWorkspaceNodes(oldRel)
		if err != nil {
			return fmt.Errorf("failed to load workspace nodes: %w", err)
		}
		targetNodes = nodes
	}

	// 3. Check remote connectivity, destination collisions, bare repositories, and divergence.
	comp := compare.New(r, ws, cfg)
	plans := make([]remoteNodePlan, 0, len(targetNodes))
	var offlineNodes []string
	var bareWarnings []string

	for _, node := range targetNodes {
		plan := remoteNodePlan{
			Node:          node,
			CaseOnlyEqual: caseOnly,
		}
		env, err := r.DetectNodeEnv(node)
		if err != nil {
			plan.Online = false
			plan.OfflineErr = err
			offlineNodes = append(offlineNodes, node)
			plans = append(plans, plan)
			continue
		}
		plan.Online = true
		plan.Env = env

		oldWT := remoteWorkDir(env, oldRel)
		newWT := remoteWorkDir(env, newRel)
		oldBare := remoteBareDir(env, oldRel)
		newBare := remoteBareDir(env, newRel)

		probe, probeErr := probeRemotePaths(r, node, env.IsWindows, oldWT, newWT, oldBare, newBare)
		if probeErr != nil {
			plan.Online = false
			plan.OfflineErr = probeErr
			offlineNodes = append(offlineNodes, node)
			plans = append(plans, plan)
			continue
		}

		plan.HasOldWT = probe.hasOldWT
		plan.HasNewWT = probe.hasNewWT
		plan.HasOldBare = probe.hasOldBare
		plan.HasNewBare = probe.hasNewBare

		// Reject an existing destination workspace directory.
		if !caseOnly && plan.HasNewWT {
			return fmt.Errorf("target directory already exists on node %q: %s", node, newWT)
		}

		// An existing bare repository is allowed because evacuation deliberately preserves it.
		if !caseOnly && plan.HasNewBare {
			if plan.HasOldBare {
				bareWarnings = append(bareWarnings, fmt.Sprintf("node %s already has both old (%s) and target (%s) .bare repositories; target .bare will be kept as-is", node, oldBare, newBare))
			} else {
				bareWarnings = append(bareWarnings, fmt.Sprintf("node %s already has target .bare repository (%s, e.g. from prior evacuate); it will be reused", node, newBare))
			}
		}

		// Reject diverged histories when both local and remote workspaces are Git repositories.
		if ws.IsGitRepo && plan.HasOldWT {
			res := comp.CompareNode(node)
			if res != nil && res.Git != nil && res.Git.CommitStatus == "diverged" {
				return fmt.Errorf("workspace has diverged with node %q; run 'am sync' to resolve before moving", node)
			}
		}

		plans = append(plans, plan)
	}

	if len(offlineNodes) > 0 && !opts.Force {
		return fmt.Errorf("cannot move while associated node(s) are offline: %s\n👉 Bring them online or pass '-f' / '--force' to move local & online nodes now (move_history.json will track the move for later reconciliation)",
			strings.Join(offlineNodes, ", "))
	}

	// 4. Print the relocation plan.
	fmt.Printf("🚚 Workspace Relocation Plan (am move)\n")
	fmt.Printf("   From: %s\n", ui.Cyan(oldRel))
	fmt.Printf("   To:   %s\n", ui.Green(newRel))
	for _, p := range plans {
		if !p.Online {
			fmt.Printf("   [%-10s] ⚠️  offline (skipped via -f; tracked in move_history.json)\n", p.Node)
			continue
		}
		fmt.Printf("   [%-10s] online (wt=%v, bare=%v)\n", p.Node, p.HasOldWT, p.HasOldBare)
	}
	for _, w := range bareWarnings {
		fmt.Printf("   ⚠️  %s\n", w)
	}

	if opts.DryRun {
		fmt.Println("ℹ️  Dry-run mode: no changes made.")
		return nil
	}

	if !opts.Yes {
		if !confirmPrompt("Proceed with relocation?") {
			fmt.Println("Cancelled.")
			return nil
		}
	}

	// 5. Move online remote copies, recording reverse operations for rollback.
	var rollbackStack []rollbackAction
	rollbackAll := func() {
		for i := len(rollbackStack) - 1; i >= 0; i-- {
			act := rollbackStack[i]
			if rbErr := remoteRenamePath(r, act.Node, act.IsWindows, act.Dst, act.Src, act.CaseOnly); rbErr != nil {
				fmt.Fprintf(os.Stderr, "⚠️  Rollback warning on %s (%s -> %s): %v\n", act.Node, act.Dst, act.Src, rbErr)
			}
		}
	}

	for _, p := range plans {
		if !p.Online {
			continue
		}
		if p.HasOldBare && (caseOnly || !p.HasNewBare) {
			oldBare := remoteBareDir(p.Env, oldRel)
			newBare := remoteBareDir(p.Env, newRel)
			if err := remoteRenamePath(r, p.Node, p.Env.IsWindows, oldBare, newBare, caseOnly); err != nil {
				rollbackAll()
				return fmt.Errorf("failed to move bare repo on %s: %w", p.Node, err)
			}
			rollbackStack = append(rollbackStack, rollbackAction{
				Node: p.Node, IsWindows: p.Env.IsWindows, Src: oldBare, Dst: newBare, CaseOnly: caseOnly,
			})
		}

		if p.HasOldWT {
			oldWT := remoteWorkDir(p.Env, oldRel)
			newWT := remoteWorkDir(p.Env, newRel)
			if err := remoteRenamePath(r, p.Node, p.Env.IsWindows, oldWT, newWT, caseOnly); err != nil {
				rollbackAll()
				return fmt.Errorf("failed to move working tree on %s: %w", p.Node, err)
			}
			rollbackStack = append(rollbackStack, rollbackAction{
				Node: p.Node, IsWindows: p.Env.IsWindows, Src: oldWT, Dst: newWT, CaseOnly: caseOnly,
			})
		}
	}

	// 6. Move the local directory.
	if err := localRenamePath(oldLocalPath, newLocalPath, caseOnly); err != nil {
		rollbackAll()
		return fmt.Errorf("failed to move local directory: %w", err)
	}

	// 7. Save settings and always record the move in move_history.json.
	if err := cfg.RenameWorkspaceSettings(oldRel, newRel); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  Warning: moved directories, but failed to update settings.json: %v\n", err)
	}
	if _, err := shelf.RenameRepoRelPath(oldRel, newRel); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  Warning: moved directories, but failed to update shelf.json: %v\n", err)
	}
	if _, err := archive.MoveRepoBackups(oldRel, newRel); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  Warning: moved directories, but failed to move archive backups: %v\n", err)
	}
	if err := cfg.RecordMove(oldRel, newRel); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  Warning: moved directories, but failed to record move_history.json: %v\n", err)
	}

	fmt.Printf("✅ Moved workspace to %s\n", ui.Green(newRel))
	fmt.Printf("👉 Run: cd %s\n", newLocalPath)
	return nil
}

// ReconcileRemoteNode moves a remote workspace and bare repository from a historical path to currentRel.
func ReconcileRemoteNode(r *runner.Runner, env *runner.NodeEnv, node, oldRel, currentRel string) error {
	oldWT := remoteWorkDir(env, oldRel)
	newWT := remoteWorkDir(env, currentRel)
	oldBare := remoteBareDir(env, oldRel)
	newBare := remoteBareDir(env, currentRel)
	caseOnly := strings.EqualFold(oldRel, currentRel)

	hasOldWT, err := remotePathExistsStrict(r, node, env.IsWindows, oldWT)
	if err != nil {
		return err
	}
	hasNewWT, err := remotePathExistsStrict(r, node, env.IsWindows, newWT)
	if err != nil {
		return err
	}
	hasOldBare, err := remotePathExistsStrict(r, node, env.IsWindows, oldBare)
	if err != nil {
		return err
	}
	hasNewBare, err := remotePathExistsStrict(r, node, env.IsWindows, newBare)
	if err != nil {
		return err
	}

	if !caseOnly && hasOldWT && hasNewWT {
		return fmt.Errorf("conflict on node %q: both historical (%s) and target (%s) directories exist; please resolve manually", node, oldWT, newWT)
	}
	if !hasOldWT && !hasOldBare {
		return fmt.Errorf("neither working tree nor bare repo found at historical path %q on node %q", oldRel, node)
	}

	if hasOldBare && (caseOnly || !hasNewBare) {
		if err := remoteRenamePath(r, node, env.IsWindows, oldBare, newBare, caseOnly); err != nil {
			return fmt.Errorf("failed to move bare repo on %s: %w", node, err)
		}
	}
	if hasOldWT && (caseOnly || !hasNewWT) {
		if err := remoteRenamePath(r, node, env.IsWindows, oldWT, newWT, caseOnly); err != nil {
			return fmt.Errorf("failed to move working tree on %s: %w", node, err)
		}
	}
	return nil
}

func remoteWorkDir(env *runner.NodeEnv, relPath string) string {
	norm := strings.TrimPrefix(filepath.ToSlash(relPath), "/")
	if env != nil && env.IsWindows {
		return "C:/Works/" + norm
	}
	return "~/Works/" + norm
}

func remoteBareDir(env *runner.NodeEnv, relPath string) string {
	norm := strings.TrimPrefix(filepath.ToSlash(relPath), "/")
	if env != nil && env.IsWindows {
		return "C:/Works/.bare/" + norm + ".git"
	}
	return "~/Works/.bare/" + norm + ".git"
}

type remoteProbeResult struct {
	hasOldWT   bool
	hasNewWT   bool
	hasOldBare bool
	hasNewBare bool
}

// probeRemotePaths checks connectivity and four paths in one SSH call, bypassing stale online-state caches.
func probeRemotePaths(r *runner.Runner, node string, isWindows bool, oldWT, newWT, oldBare, newBare string) (remoteProbeResult, error) {
	var out remoteProbeResult
	if isWindows {
		script := fmt.Sprintf(
			"Write-Output 'AM_PROBE_OK'; "+
				"Write-Output ('OLD_WT=' + [int](Test-Path -LiteralPath '%s')); "+
				"Write-Output ('NEW_WT=' + [int](Test-Path -LiteralPath '%s')); "+
				"Write-Output ('OLD_BARE=' + [int](Test-Path -LiteralPath '%s')); "+
				"Write-Output ('NEW_BARE=' + [int](Test-Path -LiteralPath '%s'))",
			psEscape(strings.ReplaceAll(oldWT, "/", `\`)),
			psEscape(strings.ReplaceAll(newWT, "/", `\`)),
			psEscape(strings.ReplaceAll(oldBare, "/", `\`)),
			psEscape(strings.ReplaceAll(newBare, "/", `\`)),
		)
		res, err := r.RunPowerShell(node, script)
		if err != nil || !strings.Contains(res.Stdout, "AM_PROBE_OK") {
			return out, fmt.Errorf("node %q unreachable: %v", node, err)
		}
		out.hasOldWT = strings.Contains(res.Stdout, "OLD_WT=1")
		out.hasNewWT = strings.Contains(res.Stdout, "NEW_WT=1")
		out.hasOldBare = strings.Contains(res.Stdout, "OLD_BARE=1")
		out.hasNewBare = strings.Contains(res.Stdout, "NEW_BARE=1")
		return out, nil
	}

	cmd := fmt.Sprintf(
		"echo AM_PROBE_OK; "+
			"if [ -e %s ]; then echo OLD_WT=1; else echo OLD_WT=0; fi; "+
			"if [ -e %s ]; then echo NEW_WT=1; else echo NEW_WT=0; fi; "+
			"if [ -e %s ]; then echo OLD_BARE=1; else echo OLD_BARE=0; fi; "+
			"if [ -e %s ]; then echo NEW_BARE=1; else echo NEW_BARE=0; fi",
		shQuote(oldWT), shQuote(newWT), shQuote(oldBare), shQuote(newBare),
	)
	res, err := r.RunSSH(node, cmd)
	if err != nil || !strings.Contains(res.Stdout, "AM_PROBE_OK") {
		return out, fmt.Errorf("node %q unreachable: %v", node, err)
	}
	out.hasOldWT = strings.Contains(res.Stdout, "OLD_WT=1")
	out.hasNewWT = strings.Contains(res.Stdout, "NEW_WT=1")
	out.hasOldBare = strings.Contains(res.Stdout, "OLD_BARE=1")
	out.hasNewBare = strings.Contains(res.Stdout, "NEW_BARE=1")
	return out, nil
}

// RemotePathExists exposes remote path probing for historical-path reconciliation in syncer.
func RemotePathExists(r *runner.Runner, node string, isWindows bool, remotePath string) bool {
	ok, err := remotePathExistsStrict(r, node, isWindows, remotePath)
	return err == nil && ok
}

func remotePathExistsStrict(r *runner.Runner, node string, isWindows bool, path string) (bool, error) {
	if isWindows {
		winPath := strings.ReplaceAll(path, "/", `\`)
		script := fmt.Sprintf("Write-Output 'AM_PROBE_OK'; if (Test-Path -LiteralPath '%s') { Write-Output 'YES' } else { Write-Output 'NO' }", psEscape(winPath))
		res, err := r.RunPowerShell(node, script)
		if err != nil || !strings.Contains(res.Stdout, "AM_PROBE_OK") {
			return false, fmt.Errorf("node %q unreachable: %v", node, err)
		}
		return strings.Contains(res.Stdout, "YES"), nil
	}
	cmd := fmt.Sprintf("echo AM_PROBE_OK; if [ -e %s ]; then echo YES; else echo NO; fi", shQuote(path))
	res, err := r.RunSSH(node, cmd)
	if err != nil || !strings.Contains(res.Stdout, "AM_PROBE_OK") {
		return false, fmt.Errorf("node %q unreachable: %v", node, err)
	}
	return strings.Contains(res.Stdout, "YES"), nil
}

func remoteRenamePath(r *runner.Runner, node string, isWindows bool, src, dst string, caseOnly bool) error {
	if isWindows {
		winSrc := strings.ReplaceAll(src, "/", `\`)
		winDst := strings.ReplaceAll(dst, "/", `\`)
		if caseOnly {
			tmpPath := fmt.Sprintf("%s.__am_tmp_%d", winSrc, time.Now().UnixNano())
			script := fmt.Sprintf(
				"Move-Item -LiteralPath '%s' -Destination '%s' -ErrorAction Stop; "+
					"try { Move-Item -LiteralPath '%s' -Destination '%s' -ErrorAction Stop } "+
					"catch { Move-Item -LiteralPath '%s' -Destination '%s' -ErrorAction SilentlyContinue; throw }",
				psEscape(winSrc), psEscape(tmpPath), psEscape(tmpPath), psEscape(winDst), psEscape(tmpPath), psEscape(winSrc),
			)
			_, err := r.RunPowerShell(node, script)
			return err
		}
		script := fmt.Sprintf(
			"if (Test-Path -LiteralPath '%s') { throw 'target already exists' }; "+
				"$parent = Split-Path -Parent '%s'; "+
				"if ($parent -and -not (Test-Path -LiteralPath $parent)) { New-Item -ItemType Directory -Force -Path $parent | Out-Null }; "+
				"Move-Item -LiteralPath '%s' -Destination '%s' -ErrorAction Stop",
			psEscape(winDst), psEscape(winDst), psEscape(winSrc), psEscape(winDst),
		)
		_, err := r.RunPowerShell(node, script)
		return err
	}

	if caseOnly {
		tmpPath := fmt.Sprintf("%s.__am_tmp_%d", src, time.Now().UnixNano())
		cmd := fmt.Sprintf(
			"if [ -e %s ] && [ ! %s -ef %s ]; then echo 'target already exists' >&2; exit 1; fi; "+
				"mv %s %s && (mv %s %s || { mv %s %s; exit 1; })",
			shQuote(dst), shQuote(src), shQuote(dst),
			shQuote(src), shQuote(tmpPath), shQuote(tmpPath), shQuote(dst), shQuote(tmpPath), shQuote(src),
		)
		_, err := r.RunSSH(node, cmd)
		return err
	}
	cmd := fmt.Sprintf(
		"if [ -e %s ]; then echo 'target already exists' >&2; exit 1; fi; mkdir -p %s && mv %s %s",
		shQuote(dst), shQuote(filepath.ToSlash(filepath.Dir(dst))), shQuote(src), shQuote(dst),
	)
	_, err := r.RunSSH(node, cmd)
	return err
}

func localRenamePath(src, dst string, caseOnly bool) error {
	if caseOnly {
		tmp := fmt.Sprintf("%s.__am_tmp_%d", src, time.Now().UnixNano())
		if err := os.Rename(src, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Rename(tmp, src)
			return err
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

func shQuote(s string) string {
	if strings.HasPrefix(s, "~/") {
		return `"$HOME"/` + "'" + strings.ReplaceAll(s[2:], "'", "'\"'\"'") + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func psEscape(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func confirmPrompt(prompt string) bool {
	fmt.Printf("❓ %s [y/N]: ", prompt)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}
