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

// RestoreOptions 保存 restore 命令的执行参数
type RestoreOptions struct {
	Node     string // 目标远端节点 (若为空则采用默认对手节点)
	From     string // 可选，指定从 .trash 中恢复的具体子目录/路径名称 (默认自动选取当前工作区的最新备份)
	Force    bool   // 若远端目标工作区已存在，强制覆盖/替换
	DryRun   bool   // 仅预览恢复动作，不实际移动
	ListOnly bool   // 仅列出远端可恢复的备份项
}

// FetchRemoteTrash 从指定远端节点读取 .trash/metadata.json 中的归档条目，并补充扫描未入库的 trash 目录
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

	// 仅当 metadata.json 不存在或为空时，fallback 探测 .trash 下的 Git 仓库 (基于 .git 判定，避免将父目录误判为仓库)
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

// Restore 从远端 .trash 捞回指定或最新的工作区归档 (反向操作 evac)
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

	// 1. 获取远端 trash 列表
	entries, err := FetchRemoteTrash(m.Runner, node)
	if err != nil {
		return fmt.Errorf("failed to inspect .trash on %s: %w", node, err)
	}

	cleanRel := filepath.ToSlash(filepath.Clean(m.WS.RelPath))

	// 2. 如果是仅查看列表模式 (-l / --list)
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

	// 3. 定位需要恢复的 entry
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
		// 默认筛选当前工作区 (cleanRel) 的备份，若无则回溯 move_history.json 中的历史路径
		cfgMgr, _ := config.New()
		matching, matchedFrom := findMatchingTrashIndices(entries, cleanRel, cfgMgr)

		if len(matching) == 0 {
			return fmt.Errorf("no backup found in .trash for workspace %q on %s\n👉 Run 'am git restore %s -l' or 'am node status %s -t' to see all available trash items", cleanRel, node, node, node)
		}
		if matchedFrom != "" {
			fmt.Printf("🕰️  Found .trash backup from historical path %s (moved to %s)\n", ui.Yellow(matchedFrom), ui.Green(cleanRel))
		}

		// 按 Timestamp 倒序，取最新的一条
		sort.Slice(matching, func(i, j int) bool {
			return entries[matching[i]].Timestamp > entries[matching[j]].Timestamp
		})
		chosenIdx = matching[0]
		chosen = &entries[chosenIdx]
	}

	// 4. 计算源路径和目标路径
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

	// 5. 检查远端目标工作区 destPath 是否已存在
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

	// 6. Dry-run 预览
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

	// 7. 更新 metadata.json (剔除已被恢复的条目)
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

	// 8. 远端执行移动与更新 metadata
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
