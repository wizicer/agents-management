package evac

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

// EvacOptions configures remote workspace evacuation.
type EvacOptions struct {
	Node   string // Remote node; use the workspace default when empty.
	Force  bool   // Allow evacuation despite unsynchronized commits or a dirty working tree.
	DryRun bool   // Preview cleanup without moving files.
}

// TrashEntry records evacuated-directory metadata for future LRU cleanup.
type TrashEntry struct {
	RelPath      string `json:"rel_path"`
	TrashRel     string `json:"trash_rel"`
	OriginalPath string `json:"original_path"`
	TrashPath    string `json:"trash_path"`
	EvacuatedAt  string `json:"evacuated_at"`
	Timestamp    int64  `json:"timestamp"`
	Branch       string `json:"branch,omitempty"`
	HeadCommit   string `json:"head_commit,omitempty"`
	Forced       bool   `json:"forced"`
}

// EvacManager coordinates safe evacuation of remote workspaces.
type EvacManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
	Cfg    *config.Manager
}

// New creates an EvacManager.
func New(r *runner.Runner, ws *workspace.Info, cfg *config.Manager) *EvacManager {
	return &EvacManager{
		Runner: r,
		WS:     ws,
		Cfg:    cfg,
	}
}

// CheckPreflightBlockers finds remote commits or uncommitted changes that block evacuation.
func CheckPreflightBlockers(res *compare.NodeCompareResult) []string {
	var blockers []string

	if res.Git != nil {
		if res.Git.CommitStatus == "behind" || res.Git.CommitStatus == "diverged" || res.Git.BehindCount > 0 {
			blockers = append(blockers, fmt.Sprintf("Remote has %d commit(s) ahead of local (Local behind %d):\n      - Remote HEAD: %s %q (%s)",
				res.Git.BehindCount, res.Git.BehindCount, res.Git.Remote.HeadCommitShort, res.Git.Remote.HeadCommitMsg, res.Git.Remote.HeadCommitDate))
		}
		if !res.Git.Remote.IsClean {
			var sample []string
			for i, f := range res.Git.Remote.ModifiedFiles {
				if i >= 3 {
					sample = append(sample, "...")
					break
				}
				sample = append(sample, f)
			}
			blockers = append(blockers, fmt.Sprintf("Remote working tree is dirty: %d modified file(s) (%s)",
				len(res.Git.Remote.ModifiedFiles), strings.Join(sample, ", ")))
		}
		if !res.Git.BranchMatch && res.Git.Remote.Branch != "" {
			blockers = append(blockers, fmt.Sprintf("Branch mismatch: local is on %q, but remote is on %q",
				res.Git.Local.Branch, res.Git.Remote.Branch))
		}
	}

	if res.Untracked != nil && (res.Untracked.RemoteOnlyCount > 0 || res.Untracked.MismatchCount > 0) {
		blockers = append(blockers, fmt.Sprintf("Remote has %d untracked file(s)",
			res.Untracked.RemoteOnlyCount+res.Untracked.MismatchCount))
	}

	return blockers
}

// Evacuate safely moves a remote workspace into .trash.
func (m *EvacManager) Evacuate(opts EvacOptions) error {
	node := opts.Node
	if node == "" {
		defaultNode, _ := m.Cfg.GetWorkspaceDefaultNode(m.WS.RelPath)
		if defaultNode == "" {
			return fmt.Errorf("no counterpart node specified or configured for this directory")
		}
		node = defaultNode
	}

	env, err := m.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to reach node %s: %w", node, err)
	}

	// 1. Use the comparison module for preflight inspection.
	cmp := compare.New(m.Runner, m.WS, m.Cfg)
	res := cmp.CompareNode(node)

	if !res.WorkspaceExists {
		if !m.Runner.Quiet {
			fmt.Printf("ℹ️  Remote workspace does not exist at %s on %s. Nothing to evacuate.\n", res.RemotePath, node)
		}
		return nil
	}

	if res.ErrorMessage != "" {
		return fmt.Errorf("failed to inspect remote workspace on %s: %s", node, res.ErrorMessage)
	}

	// 2. Check for extra remote commits and a dirty working tree.
	blockers := CheckPreflightBlockers(res)

	if len(blockers) > 0 && !opts.Force {
		fmt.Fprintf(os.Stderr, "❌ Pre-flight check blocked evacuation of remote workspace on %s:\n", node)
		for _, b := range blockers {
			fmt.Fprintf(os.Stderr, "   ⛔ %s\n", b)
		}
		fmt.Fprintf(os.Stderr, "\n💡 Options to proceed:\n")
		fmt.Fprintf(os.Stderr, "   • Pull remote changes first: run 'am pull %s' (and 'am pull %s -u .')\n", node, node)
		fmt.Fprintf(os.Stderr, "   • Force evacuate anyway:    re-run with '-f' (or '--force')\n")
		return fmt.Errorf("pre-flight check failed: remote workspace has unmerged commits or uncommitted changes")
	}

	// 3. Resolve paths and avoid name collisions.
	now := time.Now()
	timestamp := now.Unix()
	isoDate := now.Format(time.RFC3339)
	timeSuffix := now.Format("20060102_150405")

	cleanRel := filepath.ToSlash(filepath.Clean(m.WS.RelPath))
	var trashBase, remoteSrc, destPath, metaPath, trashRel string

	if env.IsWindows {
		trashBase = "C:/Works/.trash"
		remoteSrc = fmt.Sprintf("C:/Works/%s", cleanRel)
		metaPath = "C:/Works/.trash/metadata.json"
	} else {
		trashBase = "~/Works/.trash"
		remoteSrc = fmt.Sprintf("~/Works/%s", cleanRel)
		metaPath = "~/Works/.trash/metadata.json"
	}

	// Check whether the remote trash destination exists from an earlier evacuation.
	if env.IsWindows {
		checkCmd := fmt.Sprintf("Test-Path '%s/%s'", trashBase, cleanRel)
		resCheck, err := m.Runner.RunPowerShell(node, checkCmd)
		if err == nil && strings.TrimSpace(resCheck.Stdout) == "True" {
			trashRel = fmt.Sprintf("%s_%s", cleanRel, timeSuffix)
		} else {
			trashRel = cleanRel
		}
		destPath = fmt.Sprintf("%s/%s", trashBase, trashRel)
	} else {
		checkCmd := fmt.Sprintf("test -e %s/%s && echo EXISTS || echo NOT_EXISTS", trashBase, cleanRel)
		resCheck, err := m.Runner.RunSSH(node, checkCmd)
		if err == nil && strings.TrimSpace(resCheck.Stdout) == "EXISTS" {
			trashRel = fmt.Sprintf("%s_%s", cleanRel, timeSuffix)
		} else {
			trashRel = cleanRel
		}
		destPath = fmt.Sprintf("%s/%s", trashBase, trashRel)
	}

	// 4. Preview the evacuation.
	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] Remote workspace on %s is eligible for evacuation:\n", node)
		fmt.Printf("   • Remote Node:     %s\n", node)
		fmt.Printf("   • Source Path:     %s\n", remoteSrc)
		fmt.Printf("   • Trash Target:    %s\n", destPath)
		fmt.Printf("   • Metadata File:   %s\n", metaPath)
		if res.Git != nil && res.Git.Remote.HeadCommitShort != "" {
			fmt.Printf("   • Remote HEAD:     %s (%s)\n", res.Git.Remote.HeadCommitShort, res.Git.Remote.Branch)
		}
		if len(blockers) > 0 {
			fmt.Printf("   • Force Flag:      Enabled (-f bypassed %d warning(s))\n", len(blockers))
		}
		fmt.Println("\n(Dry-run mode: no changes were made on remote node.)")
		return nil
	}

	// 5. Read existing remote metadata.json and append the new record.
	var existingMetadata []TrashEntry
	if env.IsWindows {
		readMetaCmd := fmt.Sprintf("if (Test-Path '%s') { Get-Content -Raw '%s' }", metaPath, metaPath)
		resMeta, err := m.Runner.RunPowerShell(node, readMetaCmd)
		if err == nil && strings.TrimSpace(resMeta.Stdout) != "" {
			_ = json.Unmarshal([]byte(resMeta.Stdout), &existingMetadata)
		}
	} else {
		readMetaCmd := fmt.Sprintf("cat %s 2>/dev/null || true", metaPath)
		resMeta, err := m.Runner.RunSSH(node, readMetaCmd)
		if err == nil && strings.TrimSpace(resMeta.Stdout) != "" {
			_ = json.Unmarshal([]byte(resMeta.Stdout), &existingMetadata)
		}
	}

	remoteBranch := ""
	remoteHead := ""
	if res.Git != nil {
		remoteBranch = res.Git.Remote.Branch
		remoteHead = res.Git.Remote.HeadCommitShort
	}

	newEntry := TrashEntry{
		RelPath:      cleanRel,
		TrashRel:     trashRel,
		OriginalPath: remoteSrc,
		TrashPath:    destPath,
		EvacuatedAt:  isoDate,
		Timestamp:    timestamp,
		Branch:       remoteBranch,
		HeadCommit:   remoteHead,
		Forced:       opts.Force && len(blockers) > 0,
	}

	existingMetadata = append(existingMetadata, newEntry)
	metaBytes, err := json.MarshalIndent(existingMetadata, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal metadata JSON: %w", err)
	}
	metaJSON := string(metaBytes)

	// 6. Atomically move the remote directory and write metadata.json.
	if len(blockers) > 0 {
		fmt.Printf("⚠️  [FORCE] Proceeding with evacuation despite unmerged commits / uncommitted changes on %s...\n", node)
	}

	if env.IsWindows {
		psScript := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$src = '%s'
$dest = '%s'
$metaFile = '%s'
$destParent = Split-Path $dest -Parent
if (-not (Test-Path -LiteralPath $destParent)) {
    New-Item -ItemType Directory -Force -Path $destParent -ErrorAction Stop | Out-Null
}
Move-Item -LiteralPath $src -Destination $dest -Force -ErrorAction Stop
if (Test-Path -LiteralPath $src) {
    throw "source directory still exists after Move-Item (may be locked by a Windows process): $src"
}
$metaParent = Split-Path $metaFile -Parent
if (-not (Test-Path -LiteralPath $metaParent)) {
    New-Item -ItemType Directory -Force -Path $metaParent -ErrorAction Stop | Out-Null
}
$jsonContent = @'
%s
'@
[System.IO.File]::WriteAllText($metaFile, $jsonContent, [System.Text.Encoding]::UTF8)
`, remoteSrc, destPath, metaPath, metaJSON)

		_, err := m.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return fmt.Errorf("failed to evacuate remote workspace on Windows node %s: %w", node, err)
		}
	} else {
		shScript := fmt.Sprintf(`sh -c '
set -e
src="%s"
case "$src" in
  "~"/*) src="$HOME/${src#\~/}" ;;
  "~") src="$HOME" ;;
esac

dest="%s"
case "$dest" in
  "~"/*) dest="$HOME/${dest#\~/}" ;;
  "~") dest="$HOME" ;;
esac

metaFile="%s"
case "$metaFile" in
  "~"/*) metaFile="$HOME/${metaFile#\~/}" ;;
  "~") metaFile="$HOME" ;;
esac

mkdir -p "$(dirname "$dest")"
mv "$src" "$dest"

mkdir -p "$(dirname "$metaFile")"
cat << '\''EOF'\'' > "${metaFile}.tmp"
%s
EOF
mv "${metaFile}.tmp" "$metaFile"
'`, remoteSrc, destPath, metaPath, metaJSON)

		_, err := m.Runner.RunSSH(node, shScript)
		if err != nil {
			return fmt.Errorf("failed to evacuate remote workspace on %s: %w", node, err)
		}
	}

	fmt.Printf("🗑️  Remote workspace successfully evacuated on %s.\n", ui.Bold(node))
	fmt.Printf("   📂 Moved:    %s ➔ %s\n", remoteSrc, ui.Cyan(destPath))
	fmt.Printf("   📋 Metadata: recorded in %s (total %d item(s) in trash)\n", metaPath, len(existingMetadata))
	return nil
}
