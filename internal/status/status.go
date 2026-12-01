package status

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/evac"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

// StatusOptions configures workspace status inspection.
type StatusOptions struct {
	TargetNode string // Explicit target node; otherwise use the workspace default when configured.
	AllNodes   bool   // Compare all managed nodes.
	JSON       bool   // Output formatted JSON.
}

// NodeStatusReport aggregates workspace state for one counterpart node.
type NodeStatusReport struct {
	Node            string                     `json:"node"`
	IsDefaultNode   bool                       `json:"is_default_node"`
	RemotePath      string                     `json:"remote_path"`
	RemoteOS        string                     `json:"remote_os"`
	Online          bool                       `json:"online"`
	WorkspaceExists bool                       `json:"workspace_exists"`
	Evacuated       *evac.TrashEntry           `json:"evacuated,omitempty"`
	ErrorMessage    string                     `json:"error_message,omitempty"`
	LocalBranch     string                     `json:"local_branch"`
	RemoteBranch    string                     `json:"remote_branch,omitempty"`
	LocalHead       string                     `json:"local_head"`
	RemoteHead      string                     `json:"remote_head,omitempty"`
	UpstreamState   string                     `json:"upstream_state"` // "in_sync", "ahead", "behind", "diverged", "workspace_missing", "unreachable"
	AheadCount      int                        `json:"ahead_count,omitempty"`
	BehindCount     int                        `json:"behind_count,omitempty"`
	RelationSummary string                     `json:"relation_summary"`
	LocalDirty      bool                       `json:"local_dirty"`
	LocalUntracked  int                        `json:"local_untracked"`
	RemoteDirty     bool                       `json:"remote_dirty"`
	RemoteUntracked int                        `json:"remote_untracked"`
	LocalSize       *compare.WorkspaceSizeInfo `json:"local_size,omitempty"`
	RemoteSize      *compare.WorkspaceSizeInfo `json:"remote_size,omitempty"`
	AuthTrust       string                     `json:"auth_trust"` // "active", "not_registered", "unreachable"
	Suggestion      string                     `json:"suggestion"`
	RawComparison   *compare.NodeCompareResult `json:"raw_comparison,omitempty"`
}

// StatusManager summarizes distributed workspace relationships and synchronization state.
type StatusManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
	Cfg    *config.Manager
}

// New creates a StatusManager.
func New(r *runner.Runner, ws *workspace.Info, cfg *config.Manager) *StatusManager {
	return &StatusManager{
		Runner: r,
		WS:     ws,
		Cfg:    cfg,
	}
}

// Inspect probes and reports local-to-remote relationships and upstream/downstream state.
func (m *StatusManager) Inspect(opts StatusOptions) error {
	defaultNode, _ := m.Cfg.GetWorkspaceDefaultNode(m.WS.RelPath)
	var targetNodes []string

	if opts.AllNodes {
		wsNodes, err := m.Cfg.GetWorkspaceNodes(m.WS.RelPath)
		if err != nil {
			return fmt.Errorf("failed to load workspace nodes: %w", err)
		}
		if len(wsNodes) == 0 {
			return fmt.Errorf("no associated counterpart nodes configured for current workspace.\n👉 Run 'am git node add <node>' or 'am git node default <node>' to associate counterpart nodes")
		}
		targetNodes = append(targetNodes, wsNodes...)
	} else if opts.TargetNode != "" {
		targetNodes = append(targetNodes, opts.TargetNode)
	} else if defaultNode != "" {
		targetNodes = append(targetNodes, defaultNode)
	} else {
		// No explicit node was supplied and the workspace has no default counterpart.
		wsNodes, _ := m.Cfg.GetWorkspaceNodes(m.WS.RelPath)
		if len(wsNodes) > 0 {
			var coloredNames []string
			for _, n := range wsNodes {
				coloredNames = append(coloredNames, ui.BoldCyan(n))
			}
			return fmt.Errorf("no default node configured for this directory.\n\nAssociated nodes: %s\n\n👉 Run 'am git node default <node>' to set default node, or run 'am status -a' to inspect all associated nodes.", strings.Join(coloredNames, ", "))
		}
		nodes, _ := m.Cfg.LoadNodes()
		if len(nodes) > 0 {
			var coloredNames []string
			for _, n := range nodes {
				coloredNames = append(coloredNames, ui.BoldCyan(n.Name))
			}
			return fmt.Errorf("no counterpart node configured for this directory.\n\nAvailable nodes: %s\n\n👉 Run 'am git node default <node>' to set default node, or specify: 'am status <node>' (or 'am status -a')", strings.Join(coloredNames, ", "))
		}
		return fmt.Errorf("no counterpart node configured for this directory.\n\n(No managed nodes registered yet. Use 'am node add <node>' to register one.)")
	}

	comparator := compare.New(m.Runner, m.WS, m.Cfg)
	comparator.IncludeSize = opts.AllNodes
	ledger, _ := m.Cfg.LoadLedger()

	var reports []*NodeStatusReport
	for _, node := range targetNodes {
		report := m.inspectSingleNode(node, node == defaultNode, comparator, ledger)
		reports = append(reports, report)
	}

	if opts.JSON {
		data, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	m.printDashboard(reports, defaultNode, opts.AllNodes)
	return nil
}

func (m *StatusManager) inspectSingleNode(node string, isDefault bool, comp *compare.Comparator, ledger *config.AuthLedger) *NodeStatusReport {
	cmpRes := comp.CompareNode(node)

	report := &NodeStatusReport{
		Node:          node,
		IsDefaultNode: isDefault,
		RemotePath:    cmpRes.RemotePath,
		RemoteOS:      cmpRes.RemoteOS,
		LocalBranch:   m.WS.Branch,
		RawComparison: cmpRes,
	}

	// Check authorization ledger entries.
	hasLedgerRecord := false
	if ledger != nil {
		for _, g := range ledger.Grants {
			if g.From == node || g.To == node {
				hasLedgerRecord = true
				break
			}
		}
	}
	if hasLedgerRecord {
		report.AuthTrust = "registered in local ledger"
	} else {
		report.AuthTrust = "not recorded in ledger"
	}

	if cmpRes.Size != nil && comp.IncludeSize {
		report.LocalSize = &cmpRes.Size.Local
		report.RemoteSize = &cmpRes.Size.Remote
	}

	isMissingWorkspace := !cmpRes.WorkspaceExists && strings.HasPrefix(cmpRes.ErrorMessage, "remote workspace does not exist")
	if cmpRes.ErrorMessage != "" && !isMissingWorkspace {
		report.Online = false
		report.UpstreamState = "unreachable"
		report.ErrorMessage = cmpRes.ErrorMessage
		report.RelationSummary = "Node unreachable via SSH"
		report.Suggestion = fmt.Sprintf("Check SSH connection to %q and verify hostname configuration in ~/.ssh/config", node)
		return report
	}

	report.Online = true
	report.WorkspaceExists = cmpRes.WorkspaceExists

	if !cmpRes.WorkspaceExists {
		if entry := findEvacuatedTrashEntry(m.Runner, m.Cfg, node, m.WS.RelPath); entry != nil {
			report.Evacuated = entry
			report.UpstreamState = "evacuated"
			report.RelationSummary = fmt.Sprintf("Evacuated to .trash (%s)", entry.TrashPath)
			report.Suggestion = fmt.Sprintf("Run 'am git restore %s' to restore from .trash, or 'am push %s' to re-initialize.", node, node)
			return report
		}
		report.UpstreamState = "workspace_missing"
		report.RelationSummary = "Remote workspace not initialized"
		report.Suggestion = fmt.Sprintf("Run 'am push %s' to initialize and clone workspace on remote node", node)
		return report
	}

	if cmpRes.Git != nil {
		report.LocalHead = cmpRes.Git.Local.HeadCommitShort
		report.RemoteHead = cmpRes.Git.Remote.HeadCommitShort
		report.RemoteBranch = cmpRes.Git.Remote.Branch
		report.LocalDirty = !cmpRes.Git.Local.IsClean
		report.RemoteDirty = !cmpRes.Git.Remote.IsClean
		report.AheadCount = cmpRes.Git.AheadCount
		report.BehindCount = cmpRes.Git.BehindCount
		report.UpstreamState = cmpRes.Git.CommitStatus
		report.RelationSummary = cmpRes.Git.Summary

		// Generate action recommendations.
		switch cmpRes.Git.CommitStatus {
		case "in_sync":
			if report.RemoteDirty {
				report.Suggestion = fmt.Sprintf("Commits are in sync, but remote workspace has uncommitted changes.")
			} else if report.LocalDirty {
				report.Suggestion = "Commits are in sync. Local workspace has uncommitted changes."
			} else {
				report.Suggestion = fmt.Sprintf("Everything up to date with %s.", node)
			}
		case "ahead":
			report.Suggestion = fmt.Sprintf("Local is ahead by %d commit(s). Run 'am push' (or 'am push %s') to sync to remote.", cmpRes.Git.AheadCount, node)
		case "behind":
			report.Suggestion = fmt.Sprintf("Remote is ahead by %d commit(s). Run 'am pull' (or 'am pull %s') to update local workspace.", cmpRes.Git.BehindCount, node)
		case "diverged":
			report.Suggestion = fmt.Sprintf("Branches have diverged! Check differences via 'am compare %s' before pulling or pushing.", node)
		default:
			report.Suggestion = cmpRes.Git.Summary
		}
	}

	if cmpRes.Untracked != nil {
		report.LocalUntracked = cmpRes.Untracked.LocalOnlyCount
		report.RemoteUntracked = cmpRes.Untracked.RemoteOnlyCount
	}

	if cmpRes.Size != nil && comp.IncludeSize {
		report.LocalSize = &cmpRes.Size.Local
		report.RemoteSize = &cmpRes.Size.Remote
	}

	return report
}

// CollectDifferences gathers all differences from the local workspace, or returns an empty slice.
func (r *NodeStatusReport) CollectDifferences() []string {
	var diffs []string

	// 1. Offline node or connectivity failure.
	if !r.Online {
		diffs = append(diffs, ui.Badge("Host", "Offline / Unreachable", "red"))
		return diffs
	}

	// 2. The remote workspace is uninitialized or has been evacuated to .trash.
	if !r.WorkspaceExists {
		if r.Evacuated != nil {
			diffs = append(diffs, ui.Badge("Workspace", "Evacuated (in .trash)", "cyan"))
		} else {
			diffs = append(diffs, ui.Badge("Workspace", "Remote Not Initialized", "yellow"))
		}
		return diffs
	}

	// 3. Local and remote branch names differ.
	if r.RemoteBranch != "" && r.LocalBranch != "" && r.LocalBranch != r.RemoteBranch {
		diffs = append(diffs, ui.Badge("Branch", fmt.Sprintf("local(%s) ≠ remote(%s)", r.LocalBranch, r.RemoteBranch), "magenta"))
	}

	// 4. Git history and upstream/downstream differences.
	switch r.UpstreamState {
	case "ahead":
		diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Local Ahead +%d", r.AheadCount), "green"))
	case "behind":
		diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Local Behind -%d", r.BehindCount), "yellow"))
	case "diverged":
		diffs = append(diffs, ui.Badge("Git", fmt.Sprintf("Diverged (+%d, -%d)", r.AheadCount, r.BehindCount), "red"))
	}

	// 5. Uncommitted working-tree changes.
	if r.LocalDirty && r.RemoteDirty {
		diffs = append(diffs, ui.Badge("Working Tree", "Both Local & Remote Dirty", "yellow"))
	} else if r.LocalDirty {
		diffs = append(diffs, ui.Badge("Working Tree", "Local Dirty", "yellow"))
	} else if r.RemoteDirty {
		diffs = append(diffs, ui.Badge("Working Tree", "Remote Dirty", "yellow"))
	}

	// 6. Untracked-file differences.
	if r.LocalUntracked > 0 && r.RemoteUntracked > 0 {
		diffs = append(diffs, ui.Badge("Untracked", fmt.Sprintf("Local +%d, Remote +%d", r.LocalUntracked, r.RemoteUntracked), "yellow"))
	} else if r.LocalUntracked > 0 {
		diffs = append(diffs, ui.Badge("Untracked", fmt.Sprintf("Local +%d", r.LocalUntracked), "yellow"))
	} else if r.RemoteUntracked > 0 {
		diffs = append(diffs, ui.Badge("Untracked", fmt.Sprintf("Remote +%d", r.RemoteUntracked), "yellow"))
	}

	// 7. OS and working-environment differences.
	if r.RemoteOS != "" && !strings.EqualFold(r.RemoteOS, runtime.GOOS) {
		diffs = append(diffs, ui.Badge("Environment", fmt.Sprintf("OS: local(%s) ⟷ remote(%s)", runtime.GOOS, r.RemoteOS), "cyan"))
	}

	return diffs
}

func (m *StatusManager) printDashboard(reports []*NodeStatusReport, defaultNode string, showStorage bool) {
	fmt.Println(strings.Repeat("=", 80))
	fmt.Println("📊 Agents Management Status Dashboard")
	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("📁 Local Workspace:  %s (%s)\n", m.WS.RepoRoot, ui.Cyan(m.WS.RelPath))
	fmt.Printf("🌿 Local Git Branch:  %s\n", ui.Bold(m.WS.Branch))
	if showStorage && len(reports) > 0 && reports[0].LocalSize != nil {
		fmt.Printf("💾 Local Storage:     %s\n", reports[0].LocalSize.FormatSummary())
	}
	if defaultNode != "" {
		fmt.Printf("🎯 Workspace Node:   %s (configured for %s)\n", ui.Cyan(defaultNode), m.WS.RelPath)
	} else {
		fmt.Printf("🎯 Workspace Node:   (not set for %s, configure with 'am git node default <name>')\n", m.WS.RelPath)
	}
	fmt.Println()

	for idx, r := range reports {
		nodeLabel := ui.Bold(r.Node)
		if r.IsDefaultNode {
			nodeLabel += " " + ui.Cyan("[Default]")
		}

		fmt.Printf("--------------------------------------------------------------------------------\n")
		fmt.Printf("🖥️  Remote Target: %s\n", nodeLabel)
		fmt.Printf("--------------------------------------------------------------------------------\n")

		diffs := r.CollectDifferences()
		if len(diffs) > 0 {
			fmt.Printf("   ⚡ %s %s\n\n", ui.BoldYellow("Differences Detected:"), strings.Join(diffs, " "))
		}

		if !r.Online {
			fmt.Printf("   📶 Connection:    %s\n", ui.BoldRed("❌ OFFLINE / UNREACHABLE"))
			fmt.Printf("   ⚠️  Error:         %s\n", r.ErrorMessage)
			fmt.Printf("   💡 Suggestion:    %s\n\n", r.Suggestion)
			continue
		}

		connDesc := r.RemoteOS
		if r.RemoteOS != "" && !strings.EqualFold(r.RemoteOS, runtime.GOOS) {
			connDesc = ui.Cyan(fmt.Sprintf("%s (different from local %s)", r.RemoteOS, runtime.GOOS))
		}
		fmt.Printf("   📶 Connection:    Online (%s)\n", connDesc)
		fmt.Printf("   🌐 Remote Path:   %s\n", r.RemotePath)

		if !r.WorkspaceExists {
			if r.Evacuated != nil {
				fmt.Printf("   📂 Workspace:     %s\n", ui.Cyan("🗑️  Evacuated (in .trash)"))
				evacDetail := r.Evacuated.TrashPath
				if r.Evacuated.EvacuatedAt != "" {
					evacDetail += fmt.Sprintf(" (evacuated: %s)", r.Evacuated.EvacuatedAt)
				}
				fmt.Printf("   🗑️  Trash Path:    %s\n", evacDetail)
			} else {
				fmt.Printf("   📂 Workspace:     %s\n", ui.BoldYellow("⚠️  Not Created Yet"))
			}
			fmt.Printf("   💡 Suggestion:    %s\n\n", r.Suggestion)
			continue
		}

		// Highlight branch mismatches prominently.
		if r.RemoteBranch != "" {
			if r.LocalBranch != r.RemoteBranch {
				fmt.Printf("   🌿 Branch:        Local: %s | Remote: %s (%s)\n",
					ui.Bold(r.LocalBranch), ui.Bold(r.RemoteBranch), ui.BoldMagenta("⚠️  Branch Mismatch"))
			} else {
				fmt.Printf("   🌿 Branch:        %s\n", r.LocalBranch)
			}
		}

		// Git upstream/downstream state.
		switch r.UpstreamState {
		case "ahead":
			fmt.Printf("   🚀 Git Commits:   %s %s\n", ui.BoldGreen("⬆️ "), ui.BoldGreen(fmt.Sprintf("Local Ahead (+%d commits)", r.AheadCount)))
		case "behind":
			fmt.Printf("   📥 Git Commits:   %s %s\n", ui.BoldYellow("⬇️ "), ui.BoldYellow(fmt.Sprintf("Local Behind (-%d commits)", r.BehindCount)))
		case "diverged":
			fmt.Printf("   🔀 Git Commits:   %s %s\n", ui.BoldRed("🔀"), ui.BoldRed(fmt.Sprintf("Diverged (Local +%d, Remote +%d)", r.AheadCount, r.BehindCount)))
		case "in_sync":
			fmt.Printf("   🌿 Git Commits:   In Sync\n")
		}
		if r.RemoteHead != "" && r.UpstreamState != "in_sync" {
			fmt.Printf("      - Local HEAD:  %s\n", r.LocalHead)
			fmt.Printf("      - Remote HEAD: %s\n", r.RemoteHead)
		}

		// Working-tree changes.
		if !r.LocalDirty && !r.RemoteDirty {
			fmt.Printf("   📝 Working Tree:  Clean\n")
		} else {
			localStatus := "Clean"
			if r.LocalDirty {
				localStatus = ui.BoldYellow("⚠️  Has uncommitted changes")
			}
			remoteStatus := "Clean"
			if r.RemoteDirty {
				remoteStatus = ui.BoldYellow("⚠️  Has uncommitted changes")
			}
			fmt.Printf("   📝 Working Tree:  Local: %s | Remote: %s\n", localStatus, remoteStatus)
		}

		if r.LocalUntracked > 0 || r.RemoteUntracked > 0 {
			localUntrackedStr := fmt.Sprintf("%d file(s)", r.LocalUntracked)
			if showStorage && r.LocalSize != nil && r.LocalSize.UntrackedSize > 0 {
				localUntrackedStr += fmt.Sprintf(" (%s)", untracked.FormatBytes(r.LocalSize.UntrackedSize))
			}
			remoteUntrackedStr := fmt.Sprintf("%d file(s)", r.RemoteUntracked)
			if showStorage && r.RemoteSize != nil && r.RemoteSize.UntrackedSize > 0 {
				remoteUntrackedStr += fmt.Sprintf(" (%s)", untracked.FormatBytes(r.RemoteSize.UntrackedSize))
			}
			fmt.Printf("   📦 Untracked:     Local: %s | Remote: %s\n",
				ui.Yellow(localUntrackedStr),
				ui.Yellow(remoteUntrackedStr))
		}

		if showStorage && r.LocalSize != nil && r.RemoteSize != nil && r.WorkspaceExists {
			fmt.Printf("   💾 Storage Size:  Local:  %s\n", r.LocalSize.FormatSummary())
			fmt.Printf("                     Remote: %s\n", r.RemoteSize.FormatSummary())
		}

		// Authorization ledger.
		fmt.Printf("   🔑 Trust Ledger:  %s\n", r.AuthTrust)

		// Action recommendations.
		if len(diffs) > 0 {
			fmt.Printf("   💡 Action:        %s\n", ui.BoldWhite(r.Suggestion))
		} else {
			fmt.Printf("   💡 Action:        %s\n", r.Suggestion)
		}
		if idx < len(reports)-1 {
			fmt.Println()
		}
	}
	fmt.Println()
}

func findEvacuatedTrashEntry(r *runner.Runner, cfg *config.Manager, node, relPath string) *evac.TrashEntry {
	entries, err := evac.FetchRemoteTrash(r, node)
	if err != nil || len(entries) == 0 {
		return nil
	}
	return matchTrashEntry(entries, relPath, cfg)
}

func matchTrashEntry(entries []evac.TrashEntry, relPath string, cfg *config.Manager) *evac.TrashEntry {
	pickLatest := func(target string) *evac.TrashEntry {
		var best *evac.TrashEntry
		for i := range entries {
			if entries[i].RelPath == target {
				if best == nil || entries[i].Timestamp > best.Timestamp {
					cp := entries[i]
					best = &cp
				}
			}
		}
		return best
	}

	if best := pickLatest(relPath); best != nil {
		return best
	}
	if cfg != nil {
		if ancestors, err := cfg.FindHistoricalPathsFor(relPath); err == nil {
			for _, anc := range ancestors {
				if best := pickLatest(anc.From); best != nil {
					return best
				}
			}
		}
	}
	return nil
}
