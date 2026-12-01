package evac

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
)

// RestoreOptions configures remote workspace restoration.
type RestoreOptions struct {
	Node     string // Remote node; use the workspace default when empty.
	From     string // Optional trash entry path; default to the latest backup of the current workspace.
	Force    bool   // Allow replacing an existing remote destination workspace.
	DryRun   bool   // Preview restoration without moving files.
	ListOnly bool   // List restorable remote entries only.
}

// FetchRemoteTrash reads trash metadata and discovers additional unindexed directories.
func FetchRemoteTrash(r *runner.Runner, node string) ([]TrashEntry, error) {
	env, err := r.DetectNodeEnv(node)
	if err != nil {
		return nil, fmt.Errorf("failed to reach node %s: %w", node, err)
	}

	var metaPath, trashBase string
	if env.IsWindows {
		trashBase = "C:/Works/.trash"
		metaPath = "C:/Works/.trash/metadata.json"
	} else {
		trashBase = "~/Works/.trash"
		metaPath = "~/Works/.trash/metadata.json"
	}

	var metadata []TrashEntry
	if env.IsWindows {
		readMetaCmd := fmt.Sprintf("if (Test-Path '%s') { Get-Content -Raw '%s' }", metaPath, metaPath)
		resMeta, err := r.RunPowerShell(node, readMetaCmd)
		if err == nil && strings.TrimSpace(resMeta.Stdout) != "" {
			_ = json.Unmarshal([]byte(resMeta.Stdout), &metadata)
		}
	} else {
		readMetaCmd := fmt.Sprintf("cat %s 2>/dev/null || true", metaPath)
		resMeta, err := r.RunSSH(node, readMetaCmd)
		if err == nil && strings.TrimSpace(resMeta.Stdout) != "" {
			_ = json.Unmarshal([]byte(resMeta.Stdout), &metadata)
		}
	}

	if len(metadata) > 0 {
		return metadata, nil
	}

	// Only fall back to .git-based discovery when metadata is absent or empty, avoiding parent directories.
	if env.IsWindows {
		psCmd := fmt.Sprintf(`if (Test-Path '%s') {
    Get-ChildItem -LiteralPath '%s' -Recurse -Depth 5 -Directory -Filter '.git' -Force -ErrorAction SilentlyContinue | ForEach-Object {
        $repoDir = $_.Parent.FullName.Replace('\', '/')
        $trashPrefix = '%s/'.Replace('\', '/')
        if ($repoDir.StartsWith($trashPrefix)) {
            $rel = $repoDir.Substring($trashPrefix.Length)
            $rel
        }
    }
}`, trashBase, trashBase, trashBase)
		resList, err := r.RunPowerShell(node, psCmd)
		if err == nil {
			lines := strings.Split(strings.ReplaceAll(resList.Stdout, "\r\n", "\n"), "\n")
			for _, line := range lines {
				rel := strings.TrimSpace(line)
				if rel != "" {
					metadata = append(metadata, TrashEntry{
						RelPath:      rel,
						TrashRel:     rel,
						OriginalPath: fmt.Sprintf("C:/Works/%s", rel),
						TrashPath:    fmt.Sprintf("C:/Works/.trash/%s", rel),
					})
				}
			}
		}
	} else {
		shCmd := fmt.Sprintf(`sh -c '
d="%s"
case "$d" in
  "~"/*) d="$HOME/${d#\~/}" ;;
  "~") d="$HOME" ;;
esac
if [ -d "$d" ]; then
    find "$d" -mindepth 2 -maxdepth 6 -name ".git" -type d 2>/dev/null | while IFS= read -r g; do
        repoDir=$(dirname "$g")
        echo "${repoDir#$d/}"
    done
fi
'`, trashBase)
		resList, err := r.RunSSH(node, shCmd)
		if err == nil {
			lines := strings.Split(resList.Stdout, "\n")
			for _, line := range lines {
				rel := strings.TrimSpace(line)
				if rel != "" {
					metadata = append(metadata, TrashEntry{
						RelPath:      rel,
						TrashRel:     rel,
						OriginalPath: fmt.Sprintf("~/Works/%s", rel),
						TrashPath:    fmt.Sprintf("~/Works/.trash/%s", rel),
					})
				}
			}
		}
	}

	return metadata, nil
}

// Restore reverses evacuation by restoring a specified or latest remote trash entry.
func (m *EvacManager) Restore(opts RestoreOptions) error {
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

	// 1. Fetch the remote trash entries.
	entries, err := FetchRemoteTrash(m.Runner, node)
	if err != nil {
		return fmt.Errorf("failed to inspect .trash on %s: %w", node, err)
	}

	cleanRel := filepath.ToSlash(filepath.Clean(m.WS.RelPath))

	// 2. Handle list-only mode.
	if opts.ListOnly {
		fmt.Printf("🗑️  Available Trash Backups on %s (.trash):\n", ui.BoldCyan(node))
		if len(entries) == 0 {
			fmt.Println("  (No backups found in .trash)")
			return nil
		}
		for i, e := range entries {
			isCurrent := e.RelPath == cleanRel
			marker := "  "
			if isCurrent {
				marker = "➔ "
			}
			branchInfo := ""
			if e.Branch != "" || e.HeadCommit != "" {
				branchInfo = fmt.Sprintf(" (%s@%s)", e.Branch, e.HeadCommit)
			}
			evacTime := e.EvacuatedAt
			if evacTime == "" {
				evacTime = "unknown"
			}
			if isCurrent {
				fmt.Printf("%s%d. %s%s %s\n", marker, i+1, ui.BoldCyan(e.TrashRel), branchInfo, ui.BoldGreen("[current workspace]"))
			} else {
				fmt.Printf("%s%d. %s%s\n", marker, i+1, ui.Bold(e.TrashRel), branchInfo)
			}
			fmt.Printf("     • Original:     %s\n", e.OriginalPath)
			fmt.Printf("     • Evacuated At: %s\n", evacTime)
		}
		return nil
	}

	if len(entries) == 0 {
		return fmt.Errorf("no backups found in .trash on %s", node)
	}

	// 3. Locate the entry to restore.
	var chosen *TrashEntry
	var chosenIdx = -1

	if opts.From != "" {
		for i, e := range entries {
			if e.TrashRel == opts.From || e.RelPath == opts.From || filepath.Base(e.TrashRel) == opts.From {
				chosen = &entries[i]
				chosenIdx = i
				break
			}
		}
		if chosen == nil {
			return fmt.Errorf("specified backup %q not found in .trash on %s (run 'am git restore %s -l' to list all)", opts.From, node, node)
		}
	} else {
		// Try the current workspace path first, then historical paths from move_history.json.
		cfgMgr, _ := config.New()
		matching, matchedFrom := findMatchingTrashIndices(entries, cleanRel, cfgMgr)

		if len(matching) == 0 {
			return fmt.Errorf("no backup found in .trash for workspace %q on %s\n👉 Run 'am git restore %s -l' or 'am node status %s -t' to see all available trash items", cleanRel, node, node, node)
		}
		if matchedFrom != "" {
			fmt.Printf("🕰️  Found .trash backup from historical path %s (moved to %s)\n", ui.Yellow(matchedFrom), ui.Green(cleanRel))
		}

		// Select the newest entry by descending timestamp.
		sort.Slice(matching, func(i, j int) bool {
			return entries[matching[i]].Timestamp > entries[matching[j]].Timestamp
		})
		chosenIdx = matching[0]
		chosen = &entries[chosenIdx]
	}

	// 4. Resolve source and destination paths.
	var srcPath, destPath, metaPath string
	if env.IsWindows {
		metaPath = "C:/Works/.trash/metadata.json"
		if chosen.TrashPath != "" {
			srcPath = chosen.TrashPath
		} else {
			srcPath = fmt.Sprintf("C:/Works/.trash/%s", chosen.TrashRel)
		}
		if chosen.OriginalPath != "" {
			destPath = chosen.OriginalPath
		} else {
			destPath = fmt.Sprintf("C:/Works/%s", chosen.RelPath)
		}
	} else {
		metaPath = "~/Works/.trash/metadata.json"
		if chosen.TrashPath != "" {
			srcPath = chosen.TrashPath
		} else {
			srcPath = fmt.Sprintf("~/Works/.trash/%s", chosen.TrashRel)
		}
		if chosen.OriginalPath != "" {
			destPath = chosen.OriginalPath
		} else {
			destPath = fmt.Sprintf("~/Works/%s", chosen.RelPath)
		}
	}

	// 5. Check whether the remote destination already exists.
	destExists := false
	if env.IsWindows {
		checkCmd := fmt.Sprintf("Test-Path '%s'", destPath)
		resCheck, err := m.Runner.RunPowerShell(node, checkCmd)
		if err == nil && strings.TrimSpace(resCheck.Stdout) == "True" {
			destExists = true
		}
	} else {
		checkCmd := fmt.Sprintf("test -e %s && echo EXISTS || echo NOT_EXISTS", destPath)
		resCheck, err := m.Runner.RunSSH(node, checkCmd)
		if err == nil && strings.TrimSpace(resCheck.Stdout) == "EXISTS" {
			destExists = true
		}
	}

	if destExists && !opts.Force {
		return fmt.Errorf("remote destination workspace already exists on %s:\n   ⛔ %s\n💡 Options to proceed:\n   • Overwrite/replace with backup: re-run with '-f' (or '--force')\n   • Evacuate current workspace first: run 'am git evac %s'", node, destPath, node)
	}

	// 6. Preview restoration.
	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] Remote workspace on %s is eligible for restoration:\n", node)
		fmt.Printf("   • Remote Node:     %s\n", node)
		fmt.Printf("   • Trash Source:    %s\n", srcPath)
		fmt.Printf("   • Target Path:     %s\n", destPath)
		if chosen.EvacuatedAt != "" {
			fmt.Printf("   • Evacuated At:    %s\n", chosen.EvacuatedAt)
		}
		if chosen.Branch != "" || chosen.HeadCommit != "" {
			fmt.Printf("   • Branch / HEAD:   %s (%s)\n", chosen.Branch, chosen.HeadCommit)
		}
		if destExists {
			fmt.Printf("   • Overwrite Mode:  Enabled (-f will replace existing remote workspace)\n")
		}
		fmt.Println("\n(Dry-run mode: no changes were made on remote node.)")
		return nil
	}

	// 7. Remove the restored entry from metadata.json.
	var remainingMetadata []TrashEntry
	for i, e := range entries {
		if i != chosenIdx {
			remainingMetadata = append(remainingMetadata, e)
		}
	}
	metaBytes, err := json.MarshalIndent(remainingMetadata, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal remaining metadata JSON: %w", err)
	}
	metaJSON := string(metaBytes)

	// 8. Move the directory and update remote metadata.
	if destExists {
		fmt.Printf("⚠️  [FORCE] Replacing existing workspace on %s with restored backup...\n", node)
	}

	if env.IsWindows {
		forceArg := "false"
		if opts.Force {
			forceArg = "true"
		}
		psScript := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$src = '%s'
$dest = '%s'
$metaFile = '%s'
$force = $%s
if ($force -and (Test-Path -LiteralPath $dest)) {
    Remove-Item -Recurse -Force -LiteralPath $dest -ErrorAction Stop
}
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
`, srcPath, destPath, metaPath, forceArg, metaJSON)

		_, err := m.Runner.RunPowerShell(node, psScript)
		if err != nil {
			return fmt.Errorf("failed to restore remote workspace on Windows node %s: %w", node, err)
		}
	} else {
		forceArg := "false"
		if opts.Force {
			forceArg = "true"
		}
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

if [ "%s" = "true" ] && [ -e "$dest" ]; then
  rm -rf "$dest"
fi

mkdir -p "$(dirname "$dest")"
mv "$src" "$dest"

mkdir -p "$(dirname "$metaFile")"
cat << '\''EOF'\'' > "${metaFile}.tmp"
%s
EOF
mv "${metaFile}.tmp" "$metaFile"
'`, srcPath, destPath, metaPath, forceArg, metaJSON)

		_, err := m.Runner.RunSSH(node, shScript)
		if err != nil {
			return fmt.Errorf("failed to restore remote workspace on %s: %w", node, err)
		}
	}

	fmt.Printf("♻️  Remote workspace successfully restored on %s.\n", ui.Bold(node))
	fmt.Printf("   📂 Restored: %s ➔ %s\n", srcPath, ui.Cyan(destPath))
	fmt.Printf("   📋 Metadata: updated in %s (remaining %d item(s) in trash)\n", metaPath, len(remainingMetadata))
	return nil
}

func findMatchingTrashIndices(entries []TrashEntry, cleanRel string, cfgMgr *config.Manager) ([]int, string) {
	var matching []int
	for i, e := range entries {
		if e.RelPath == cleanRel {
			matching = append(matching, i)
		}
	}
	if len(matching) > 0 || cfgMgr == nil {
		return matching, ""
	}

	ancestors, err := cfgMgr.FindHistoricalPathsFor(cleanRel)
	if err != nil {
		return nil, ""
	}
	for _, anc := range ancestors {
		for i, e := range entries {
			if e.RelPath == anc.From {
				matching = append(matching, i)
			}
		}
		if len(matching) > 0 {
			return matching, anc.From
		}
	}
	return nil, ""
}
