package archive

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

const (
	tuiScreenRepos    = 0
	tuiScreenVersions = 1
)

const (
	tuiModeRepo    = 0 // 当前工程目录
	tuiModeSubtree = 1 // 当前目录作为父目录，显示所有子项目
	tuiModeTree    = 2 // 全局树形结构
)

type archiveTreeRow struct {
	IsDir     bool
	DirPath   string
	Label     string
	Depth     int
	Expanded  bool
	RepoCount int
	RepoIdx   int
}

type archivedRepoEntry struct {
	RelPath     string
	ArchiveDir  string
	Versions    []archivedVersion
	TotalBytes  int64
	LocalStatus string // "empty", "missing", "non-empty"
	LocalPath   string
}

type archiveTUIModel struct {
	Mgr              *Manager
	ArchiveRoot      string
	WorksRoot        string
	Screen           int
	ViewMode         int
	ScopeRel         string
	InWorksScope     bool
	CurrentRepoRel   string
	Repos            []archivedRepoEntry
	FilteredIdx      []int
	TreeRows         []archiveTreeRow
	CollapsedDirs    map[string]bool
	EmptyFocusedRepo *archivedRepoEntry
	SelectedRepo     int
	SelectedVer      int
	FilterQuery    string
	Filtering      bool
	ConfirmPrompt  string
	ConfirmAction  func()
	StatusMessage  string
	StatusIsError  bool
	TermRows       int
	TermCols       int
}

// RunArchiveTUI 启动交互式归档管理与恢复 TUI
func (m *Manager) RunArchiveTUI() error {
	return m.RunArchiveTUIWithScope(false)
}

// RunArchiveTUIWithScope 启动交互式归档管理与恢复 TUI（支持默认作用域或 --all 全局树形视图）
func (m *Manager) RunArchiveTUIWithScope(all bool) error {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		return fmt.Errorf("interactive TUI mode requires an interactive terminal (stdin/stdout must be a TTY)")
	}

	archiveRoot, err := ResolveArchiveRoot()
	if err != nil {
		return err
	}
	worksRoot, err := workspace.GetWorksRoot()
	if err != nil {
		return err
	}

	scopeRel, inWorks := detectArchiveScopeRel(worksRoot)
	var currentRepoRel string
	if m.WS != nil && m.WS.RelPath != "" {
		currentRepoRel = m.WS.RelPath
	}

	initialMode := tuiModeTree
	if !all {
		if currentRepoRel != "" {
			initialMode = tuiModeRepo
		} else if inWorks {
			initialMode = tuiModeSubtree
		}
	}

	model := &archiveTUIModel{
		Mgr:            m,
		ArchiveRoot:    archiveRoot,
		WorksRoot:      worksRoot,
		Screen:         tuiScreenRepos,
		ViewMode:       initialMode,
		ScopeRel:       scopeRel,
		InWorksScope:   inWorks,
		CurrentRepoRel: currentRepoRel,
		CollapsedDirs:  make(map[string]bool),
	}
	model.reloadRepos()

	// 如果初始处于当前工程模式，有归档则直接聚焦二级版本视图；若无归档则自动回退到子树或全局树形视图
	if initialMode == tuiModeRepo && currentRepoRel != "" {
		found := false
		for _, r := range model.Repos {
			if r.RelPath == currentRepoRel {
				model.SelectedRepo = 0
				model.Screen = tuiScreenVersions
				model.SelectedVer = 0
				found = true
				break
			}
		}
		if !found {
			if inWorks {
				model.ViewMode = tuiModeSubtree
				model.applyFilter()
			}
			if len(model.FilteredIdx) == 0 {
				model.ViewMode = tuiModeTree
				model.applyFilter()
			}
			model.Screen = tuiScreenRepos
		}
	} else if initialMode == tuiModeSubtree && len(model.FilteredIdx) == 0 {
		model.ViewMode = tuiModeTree
		model.applyFilter()
	}

	tc, err := setupArchiveTerminal()
	if err != nil {
		return err
	}
	defer tc.restore()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	done := make(chan struct{})
	go func() {
		select {
		case <-sigChan:
			tc.restore()
			os.Exit(0)
		case <-done:
		}
	}()
	defer close(done)

	for {
		model.TermRows, model.TermCols = getArchiveTermSize()
		renderArchiveTUIFrame(model)

		ev := readArchiveKeyEvent()
		if ev.Type == archKeyCtrlC {
			return nil
		}

		// 处理二次确认弹窗
		if model.ConfirmPrompt != "" {
			if ev.Type == archKeyChar && (ev.Ch == 'y' || ev.Ch == 'Y') {
				act := model.ConfirmAction
				model.ConfirmPrompt = ""
				model.ConfirmAction = nil
				if act != nil {
					act()
				}
			} else if ev.Type == archKeyEsc || (ev.Type == archKeyChar && (ev.Ch == 'n' || ev.Ch == 'N' || ev.Ch == 'q' || ev.Ch == 'Q')) || ev.Type == archKeyEnter {
				model.ConfirmPrompt = ""
				model.ConfirmAction = nil
				model.setStatus("Cancelled.", false)
			}
			continue
		}

		// 处理搜索过滤输入模式
		if model.Filtering {
			switch ev.Type {
			case archKeyEsc, archKeyEnter:
				model.Filtering = false
			case archKeyBackspace:
				if len(model.FilterQuery) > 0 {
					runes := []rune(model.FilterQuery)
					model.FilterQuery = string(runes[:len(runes)-1])
					model.applyFilter()
				}
			case archKeyChar:
				if ev.Ch >= 32 {
					model.FilterQuery += string(ev.Ch)
					model.applyFilter()
				}
			}
			continue
		}

		switch ev.Type {
		case archKeyUp:
			model.moveCursor(-1)
		case archKeyDown:
			model.moveCursor(1)
		case archKeyLeft:
			if model.Screen == tuiScreenVersions {
				model.Screen = tuiScreenRepos
				model.EmptyFocusedRepo = nil
				model.StatusMessage = ""
			} else if model.Screen == tuiScreenRepos && model.ViewMode == tuiModeTree {
				if row := model.currentTreeRow(); row != nil {
					if row.IsDir && row.Expanded {
						model.CollapsedDirs[row.DirPath] = true
						model.rebuildTreeRows()
					} else if idx := strings.LastIndex(row.DirPath, "/"); idx > 0 {
						parent := row.DirPath[:idx]
						model.selectTreeDir(parent)
					} else if !row.IsDir {
						if pIdx := strings.LastIndex(model.Repos[row.RepoIdx].RelPath, "/"); pIdx > 0 {
							model.selectTreeDir(model.Repos[row.RepoIdx].RelPath[:pIdx])
						}
					}
				}
			}
		case archKeyRight, archKeyEnter:
			if model.Screen == tuiScreenRepos {
				if model.ViewMode == tuiModeTree {
					if row := model.currentTreeRow(); row != nil && row.IsDir {
						if model.CollapsedDirs[row.DirPath] {
							delete(model.CollapsedDirs, row.DirPath)
						} else {
							model.CollapsedDirs[row.DirPath] = true
						}
						model.rebuildTreeRows()
						break
					}
				}
				if repo := model.currentRepo(); repo != nil {
					model.Screen = tuiScreenVersions
					model.SelectedVer = 0
					model.StatusMessage = ""
				}
			} else if model.Screen == tuiScreenVersions {
				model.promptRestoreSelected()
			}
		case archKeyTab:
			if model.Screen == tuiScreenVersions {
				model.Screen = tuiScreenRepos
				model.EmptyFocusedRepo = nil
				model.StatusMessage = ""
			}
			model.cycleViewMode()
		case archKeyEsc:
			if model.Screen == tuiScreenVersions {
				model.Screen = tuiScreenRepos
				model.EmptyFocusedRepo = nil
				model.StatusMessage = ""
			} else if model.FilterQuery != "" {
				model.FilterQuery = ""
				model.applyFilter()
			} else {
				return nil
			}
		case archKeyChar:
			switch ev.Ch {
			case 'q', 'Q':
				return nil
			case 'j', 'J':
				model.moveCursor(1)
			case 'k', 'K':
				model.moveCursor(-1)
			case 'b', 'B', 'h', 'H':
				if model.Screen == tuiScreenVersions {
					model.Screen = tuiScreenRepos
					model.EmptyFocusedRepo = nil
					model.StatusMessage = ""
				}
			case 'm', 'M':
				if model.Screen == tuiScreenVersions {
					model.Screen = tuiScreenRepos
					model.EmptyFocusedRepo = nil
					model.StatusMessage = ""
				}
				model.cycleViewMode()
			case ' ':
				if model.Screen == tuiScreenRepos && model.ViewMode == tuiModeTree {
					if row := model.currentTreeRow(); row != nil && row.IsDir {
						if model.CollapsedDirs[row.DirPath] {
							delete(model.CollapsedDirs, row.DirPath)
						} else {
							model.CollapsedDirs[row.DirPath] = true
						}
						model.rebuildTreeRows()
					}
				}
			case '/':
				if model.Screen == tuiScreenRepos {
					model.Filtering = true
				}
			case 'r', 'R':
				if model.Screen == tuiScreenVersions {
					model.promptRestoreSelected()
				}
			case 'v', 'V':
				if model.Screen == tuiScreenVersions {
					model.verifySelectedVersion()
				}
			case 'd':
				if model.Screen == tuiScreenVersions {
					model.promptDeleteSelectedVersion()
				}
			case 'D':
				if model.Screen == tuiScreenRepos {
					model.promptDeleteSelectedRepo()
				}
			case 'p', 'P':
				if model.Screen == tuiScreenVersions {
					model.promptPruneOldVersions()
				}
			}
		}
	}
}

func (m *archiveTUIModel) reloadRepos() {
	m.Repos = nil
	if _, err := os.Stat(m.ArchiveRoot); err != nil {
		m.applyFilter()
		return
	}

	var entries []archivedRepoEntry
	_ = filepath.Walk(m.ArchiveRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || !info.IsDir() {
			return nil
		}
		versions, vErr := scanArchivedVersions(path)
		if vErr != nil || len(versions) == 0 {
			return nil
		}
		rel, rErr := filepath.Rel(m.ArchiveRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)

		var totalBytes int64
		for _, v := range versions {
			totalBytes += fileSizeOrZero(v.BundlePath) + fileSizeOrZero(v.MetaPath) + fileSizeOrZero(v.IgnoredPath)
		}

		localPath := filepath.Join(m.WorksRoot, filepath.FromSlash(relSlash))
		localStatus := inspectLocalStatus(localPath)

		entries = append(entries, archivedRepoEntry{
			RelPath:     relSlash,
			ArchiveDir:  path,
			Versions:    versions,
			TotalBytes:  totalBytes,
			LocalStatus: localStatus,
			LocalPath:   localPath,
		})
		return nil
	})

	// 按最新归档时间降序排列
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Versions[0].Timestamp != entries[j].Versions[0].Timestamp {
			return entries[i].Versions[0].Timestamp > entries[j].Versions[0].Timestamp
		}
		return entries[i].RelPath < entries[j].RelPath
	})

	m.Repos = entries
	m.applyFilter()
}

func detectArchiveScopeRel(worksRoot string) (string, bool) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}
	absCwd, err := filepath.Abs(cwd)
	if err != nil {
		return "", false
	}
	absWorks, err := filepath.Abs(worksRoot)
	if err != nil {
		return "", false
	}
	if realCwd, err := filepath.EvalSymlinks(absCwd); err == nil {
		absCwd = realCwd
	}
	if realWorks, err := filepath.EvalSymlinks(absWorks); err == nil {
		absWorks = realWorks
	}
	rel, err := filepath.Rel(absWorks, absCwd)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	return filepath.ToSlash(rel), true
}

func (m *archiveTUIModel) viewModeLabel() string {
	switch m.ViewMode {
	case tuiModeRepo:
		return "Repo"
	case tuiModeSubtree:
		if m.ScopeRel == "" {
			return "Subtree: ~/Works"
		}
		return "Subtree: " + m.ScopeRel
	default:
		return "All (Tree)"
	}
}

func (m *archiveTUIModel) cycleViewMode() {
	switch m.ViewMode {
	case tuiModeRepo:
		if m.InWorksScope {
			m.ViewMode = tuiModeSubtree
		} else {
			m.ViewMode = tuiModeTree
		}
	case tuiModeSubtree:
		m.ViewMode = tuiModeTree
	default:
		if m.CurrentRepoRel != "" {
			m.ViewMode = tuiModeRepo
		} else if m.InWorksScope {
			m.ViewMode = tuiModeSubtree
		}
	}
	m.SelectedRepo = 0
	m.applyFilter()
}

func (m *archiveTUIModel) applyFilter() {
	m.FilteredIdx = nil
	q := strings.ToLower(strings.TrimSpace(m.FilterQuery))
	for i, r := range m.Repos {
		switch m.ViewMode {
		case tuiModeRepo:
			if m.CurrentRepoRel != "" && r.RelPath != m.CurrentRepoRel {
				continue
			}
		case tuiModeSubtree:
			if m.ScopeRel != "" && r.RelPath != m.ScopeRel && !strings.HasPrefix(r.RelPath, m.ScopeRel+"/") {
				continue
			}
		}
		if q == "" || strings.Contains(strings.ToLower(r.RelPath), q) {
			m.FilteredIdx = append(m.FilteredIdx, i)
		}
	}
	if m.ViewMode == tuiModeTree {
		m.rebuildTreeRows()
		return
	}
	m.TreeRows = nil
	if m.SelectedRepo >= len(m.FilteredIdx) {
		m.SelectedRepo = len(m.FilteredIdx) - 1
	}
	if m.SelectedRepo < 0 {
		m.SelectedRepo = 0
	}
}

func (m *archiveTUIModel) rebuildTreeRows() {
	m.TreeRows = nil
	if m.CollapsedDirs == nil {
		m.CollapsedDirs = make(map[string]bool)
	}
	dirCounts := make(map[string]int)
	for _, repoIdx := range m.FilteredIdx {
		parts := strings.Split(m.Repos[repoIdx].RelPath, "/")
		for d := 1; d < len(parts); d++ {
			dirPath := strings.Join(parts[:d], "/")
			dirCounts[dirPath]++
		}
	}
	emittedDirs := make(map[string]bool)
	for _, repoIdx := range m.FilteredIdx {
		rel := m.Repos[repoIdx].RelPath
		parts := strings.Split(rel, "/")
		hiddenByCollapsed := false
		for d := 1; d < len(parts); d++ {
			dirPath := strings.Join(parts[:d], "/")
			if !emittedDirs[dirPath] {
				emittedDirs[dirPath] = true
				expanded := !m.CollapsedDirs[dirPath]
				m.TreeRows = append(m.TreeRows, archiveTreeRow{
					IsDir:     true,
					DirPath:   dirPath,
					Label:     parts[d-1],
					Depth:     d - 1,
					Expanded:  expanded,
					RepoCount: dirCounts[dirPath],
					RepoIdx:   -1,
				})
			}
			if m.CollapsedDirs[dirPath] {
				hiddenByCollapsed = true
				break
			}
		}
		if !hiddenByCollapsed {
			m.TreeRows = append(m.TreeRows, archiveTreeRow{
				IsDir:   false,
				Label:   parts[len(parts)-1],
				Depth:   len(parts) - 1,
				RepoIdx: repoIdx,
			})
		}
	}
	if m.SelectedRepo >= len(m.TreeRows) {
		m.SelectedRepo = len(m.TreeRows) - 1
	}
	if m.SelectedRepo < 0 {
		m.SelectedRepo = 0
	}
}

func (m *archiveTUIModel) currentTreeRow() *archiveTreeRow {
	if len(m.TreeRows) == 0 || m.SelectedRepo < 0 || m.SelectedRepo >= len(m.TreeRows) {
		return nil
	}
	return &m.TreeRows[m.SelectedRepo]
}

func (m *archiveTUIModel) selectTreeDir(dirPath string) {
	for i, row := range m.TreeRows {
		if row.IsDir && row.DirPath == dirPath {
			m.SelectedRepo = i
			return
		}
	}
}

func (m *archiveTUIModel) currentRepo() *archivedRepoEntry {
	if m.Screen == tuiScreenVersions && m.EmptyFocusedRepo != nil {
		return m.EmptyFocusedRepo
	}
	if m.ViewMode == tuiModeTree {
		if row := m.currentTreeRow(); row != nil && !row.IsDir && row.RepoIdx >= 0 && row.RepoIdx < len(m.Repos) {
			return &m.Repos[row.RepoIdx]
		}
		return nil
	}
	if len(m.FilteredIdx) == 0 || m.SelectedRepo < 0 || m.SelectedRepo >= len(m.FilteredIdx) {
		return nil
	}
	return &m.Repos[m.FilteredIdx[m.SelectedRepo]]
}

func (m *archiveTUIModel) currentVersion() *archivedVersion {
	repo := m.currentRepo()
	if repo == nil || len(repo.Versions) == 0 || m.SelectedVer < 0 || m.SelectedVer >= len(repo.Versions) {
		return nil
	}
	return &repo.Versions[m.SelectedVer]
}

func (m *archiveTUIModel) moveCursor(delta int) {
	if m.Screen == tuiScreenRepos {
		total := len(m.FilteredIdx)
		if m.ViewMode == tuiModeTree {
			total = len(m.TreeRows)
		}
		if total == 0 {
			return
		}
		m.SelectedRepo += delta
		if m.SelectedRepo < 0 {
			m.SelectedRepo = 0
		}
		if m.SelectedRepo >= total {
			m.SelectedRepo = total - 1
		}
		m.SelectedVer = 0
	} else if m.Screen == tuiScreenVersions {
		repo := m.currentRepo()
		if repo == nil || len(repo.Versions) == 0 {
			return
		}
		m.SelectedVer += delta
		if m.SelectedVer < 0 {
			m.SelectedVer = 0
		}
		if m.SelectedVer >= len(repo.Versions) {
			m.SelectedVer = len(repo.Versions) - 1
		}
	}
}

func (m *archiveTUIModel) setStatus(msg string, isErr bool) {
	m.StatusMessage = msg
	m.StatusIsError = isErr
}

func (m *archiveTUIModel) verifySelectedVersion() {
	v := m.currentVersion()
	if v == nil {
		return
	}
	if err := verifyBundleStandalone(v.BundlePath); err != nil {
		m.setStatus(fmt.Sprintf("❌ Verify failed (%s): %v", v.Timestamp, err), true)
	} else {
		m.setStatus(fmt.Sprintf("✅ Bundle %s verified OK!", v.Timestamp), false)
	}
}

func (m *archiveTUIModel) promptRestoreSelected() {
	repo := m.currentRepo()
	v := m.currentVersion()
	if repo == nil || v == nil {
		return
	}

	// 严格规则：目标目录不为空时不允许恢复
	repo.LocalStatus = inspectLocalStatus(repo.LocalPath)
	if repo.LocalStatus == "non-empty" {
		m.setStatus(fmt.Sprintf("⛔ Restore blocked: %s is not empty!", repo.LocalPath), true)
		return
	}

	actionDesc := "into existing empty dir"
	if repo.LocalStatus == "missing" {
		actionDesc = "creating directory"
	}

	m.ConfirmPrompt = fmt.Sprintf("Restore %s [%s] (%s)? [y/N]", repo.RelPath, v.Timestamp, actionDesc)
	relPath := repo.RelPath
	ts := v.Timestamp
	m.ConfirmAction = func() {
		origQuiet := m.Mgr.Runner.Quiet
		m.Mgr.Runner.Quiet = true
		err := m.Mgr.Unarchive(UnarchiveOptions{
			TargetRelPath: relPath,
			From:          ts,
		})
		m.Mgr.Runner.Quiet = origQuiet

		if err != nil {
			m.setStatus(fmt.Sprintf("❌ Restore failed: %v", err), true)
			return
		}
		m.reloadRepos()
		m.reselectRepo(relPath)
		m.setStatus(fmt.Sprintf("✅ Restored %s (%s) to %s", relPath, ts, filepath.Join(m.WorksRoot, filepath.FromSlash(relPath))), false)
	}
}

func (m *archiveTUIModel) promptDeleteSelectedVersion() {
	repo := m.currentRepo()
	v := m.currentVersion()
	if repo == nil || v == nil {
		return
	}

	m.ConfirmPrompt = fmt.Sprintf("Move archive %s [%s] to System Trash? [y/N]", repo.RelPath, v.Timestamp)
	relPath := repo.RelPath
	archiveDir := repo.ArchiveDir
	verCopy := *v
	m.ConfirmAction = func() {
		files := collectVersionFiles(verCopy)
		trashDst, err := moveFilesToSystemTrash(filepath.Base(relPath)+"-"+verCopy.Timestamp, files)
		if err != nil {
			m.setStatus(fmt.Sprintf("❌ Failed to move to Trash: %v", err), true)
			return
		}
		pruneEmptyParents(archiveDir, m.ArchiveRoot)
		m.reloadRepos()
		if !m.reselectRepo(relPath) {
			m.Screen = tuiScreenRepos
		} else if repoNow := m.currentRepo(); repoNow != nil && m.SelectedVer >= len(repoNow.Versions) {
			m.SelectedVer = len(repoNow.Versions) - 1
		}
		m.setStatus(fmt.Sprintf("🗑️  Moved %s to Trash (%s)", verCopy.Timestamp, trashDst), false)
	}
}

func (m *archiveTUIModel) promptDeleteSelectedRepo() {
	repo := m.currentRepo()
	if repo == nil {
		return
	}
	m.ConfirmPrompt = fmt.Sprintf("Move ALL %d archived version(s) of %s to System Trash? [y/N]", len(repo.Versions), repo.RelPath)
	relPath := repo.RelPath
	archiveDir := repo.ArchiveDir
	versions := append([]archivedVersion(nil), repo.Versions...)
	m.ConfirmAction = func() {
		var files []string
		for _, v := range versions {
			files = append(files, collectVersionFiles(v)...)
		}
		trashDst, err := moveFilesToSystemTrash(filepath.Base(relPath)+"-all", files)
		if err != nil {
			m.setStatus(fmt.Sprintf("❌ Failed to move to Trash: %v", err), true)
			return
		}
		pruneEmptyParents(archiveDir, m.ArchiveRoot)
		m.reloadRepos()
		m.setStatus(fmt.Sprintf("🗑️  Moved all archives of %s to Trash (%s)", relPath, trashDst), false)
	}
}

func (m *archiveTUIModel) promptPruneOldVersions() {
	repo := m.currentRepo()
	if repo == nil || len(repo.Versions) <= 1 {
		m.setStatus("ℹ️  Only 1 version exists; nothing older to prune.", false)
		return
	}
	oldCount := len(repo.Versions) - 1
	m.ConfirmPrompt = fmt.Sprintf("Keep latest (%s) and move %d older version(s) to System Trash? [y/N]", repo.Versions[0].Timestamp, oldCount)
	relPath := repo.RelPath
	older := append([]archivedVersion(nil), repo.Versions[1:]...)
	m.ConfirmAction = func() {
		var files []string
		for _, v := range older {
			files = append(files, collectVersionFiles(v)...)
		}
		trashDst, err := moveFilesToSystemTrash(filepath.Base(relPath)+"-pruned", files)
		if err != nil {
			m.setStatus(fmt.Sprintf("❌ Prune failed: %v", err), true)
			return
		}
		m.reloadRepos()
		m.reselectRepo(relPath)
		m.SelectedVer = 0
		m.setStatus(fmt.Sprintf("🧹 Pruned %d old version(s) to Trash (%s)", oldCount, trashDst), false)
	}
}

func (m *archiveTUIModel) reselectRepo(relPath string) bool {
	for i, idx := range m.FilteredIdx {
		if m.Repos[idx].RelPath == relPath {
			m.SelectedRepo = i
			return true
		}
	}
	return false
}

func renderArchiveTUIFrame(m *archiveTUIModel) {
	var sb strings.Builder
	sb.WriteString("\033[H\033[2J")

	width := m.TermCols
	if width <= 0 {
		width = 80
	}
	div := strings.Repeat("─", width)
	doubleDiv := strings.Repeat("═", width)

	sb.WriteString(doubleDiv + "\n")
	sb.WriteString(fmt.Sprintf(" 🗄️  Agents Management · Git Archive Manager  |  View: %s  (%s)\n", ui.BoldCyan(m.viewModeLabel()), ui.Gray(m.ArchiveRoot)))
	sb.WriteString(doubleDiv + "\n")

	if m.Screen == tuiScreenRepos {
		renderArchiveReposScreen(&sb, m, div)
	} else {
		renderArchiveVersionsScreen(&sb, m, div)
	}

	if m.ConfirmPrompt != "" {
		sb.WriteString(ui.BoldYellow(" ⚠️  "+m.ConfirmPrompt) + "\n")
	} else if m.StatusMessage != "" {
		if m.StatusIsError {
			sb.WriteString(ui.BoldRed(" "+m.StatusMessage) + "\n")
		} else {
			sb.WriteString(ui.BoldGreen(" "+m.StatusMessage) + "\n")
		}
	} else {
		sb.WriteString("\n")
	}

	sb.WriteString(div + "\n")
	if m.Screen == tuiScreenRepos {
		if m.ViewMode == tuiModeTree {
			sb.WriteString(" [↑/↓, j/k] Select   [Enter/Space] Expand/Open   [Tab/m] Mode   [/] Filter   [D] Trash   [q] Quit\n")
		} else {
			sb.WriteString(" [↑/↓, j/k] Select   [Enter] Open Versions   [Tab/m] Mode   [/] Filter   [D] Trash   [q] Quit\n")
		}
	} else {
		sb.WriteString(" [↑/↓, j/k] Select   [Enter/r] Restore   [v] Verify   [d] Trash   [p] Prune   [Tab/m] Mode   [b/Esc] Back   [q] Quit\n")
	}

	fmt.Print(sb.String())
}

func renderArchiveReposScreen(sb *strings.Builder, m *archiveTUIModel, div string) {
	filterBar := ""
	if m.Filtering {
		filterBar = fmt.Sprintf("  |  🔍 Filter: %s_", ui.BoldYellow(m.FilterQuery))
	} else if m.FilterQuery != "" {
		filterBar = fmt.Sprintf("  |  🔍 Filter: %s (Esc to clear)", ui.Yellow(m.FilterQuery))
	}
	sb.WriteString(fmt.Sprintf(" 📦 Archived Repositories: %d  |  View: %s%s\n", len(m.FilteredIdx), ui.BoldCyan(m.viewModeLabel()), filterBar))
	sb.WriteString(div + "\n")

	if m.ViewMode == tuiModeTree {
		if len(m.TreeRows) == 0 {
			sb.WriteString("\n  ℹ️  No matching archived repositories found.\n\n")
			return
		}
		maxRows := m.TermRows - 10
		if maxRows < 3 {
			maxRows = 3
		}
		start := 0
		if m.SelectedRepo >= maxRows {
			start = m.SelectedRepo - maxRows + 1
		}
		end := start + maxRows
		if end > len(m.TreeRows) {
			end = len(m.TreeRows)
		}
		for i := start; i < end; i++ {
			row := m.TreeRows[i]
			cursor := "  "
			if i == m.SelectedRepo {
				cursor = "👉"
			}
			indent := strings.Repeat("  ", row.Depth)
			var line string
			if row.IsDir {
				arrow := "▾"
				if !row.Expanded {
					arrow = "▸"
				}
				line = fmt.Sprintf("%s %s%s 📁 %s (%d)", cursor, indent, arrow, row.Label, row.RepoCount)
			} else {
				r := m.Repos[row.RepoIdx]
				badge := formatLocalStatusBadge(r.LocalStatus)
				latest := r.Versions[0].Timestamp
				line = fmt.Sprintf("%s %s📄 %-28s  %2d ver(s)  %9s  latest:%s  %s",
					cursor, indent, row.Label, len(r.Versions), formatArchiveBytes(r.TotalBytes), latest, badge)
			}
			if i == m.SelectedRepo {
				sb.WriteString(ui.BoldCyan(line) + "\n")
			} else {
				sb.WriteString(line + "\n")
			}
		}
		return
	}

	if len(m.FilteredIdx) == 0 {
		sb.WriteString("\n  ℹ️  No matching archived repositories found.\n\n")
		return
	}

	maxRows := m.TermRows - 10
	if maxRows < 3 {
		maxRows = 3
	}
	start := 0
	if m.SelectedRepo >= maxRows {
		start = m.SelectedRepo - maxRows + 1
	}
	end := start + maxRows
	if end > len(m.FilteredIdx) {
		end = len(m.FilteredIdx)
	}

	for i := start; i < end; i++ {
		r := m.Repos[m.FilteredIdx[i]]
		cursor := "  "
		if i == m.SelectedRepo {
			cursor = "👉"
		}

		badge := formatLocalStatusBadge(r.LocalStatus)
		latest := r.Versions[0].Timestamp
		line := fmt.Sprintf("%s %-38s  %2d ver(s)  %9s  latest:%s  %s",
			cursor, r.RelPath, len(r.Versions), formatArchiveBytes(r.TotalBytes), latest, badge)
		if i == m.SelectedRepo {
			sb.WriteString(ui.BoldCyan(line) + "\n")
		} else {
			sb.WriteString(line + "\n")
		}
	}
}

func renderArchiveVersionsScreen(sb *strings.Builder, m *archiveTUIModel, div string) {
	repo := m.currentRepo()
	if repo == nil {
		return
	}
	repo.LocalStatus = inspectLocalStatus(repo.LocalPath)
	sb.WriteString(fmt.Sprintf(" 📁 Repo: %s  |  Local: %s  %s\n",
		ui.BoldCyan(repo.RelPath), repo.LocalPath, formatLocalStatusBadge(repo.LocalStatus)))
	sb.WriteString(div + "\n")

	if len(repo.Versions) == 0 {
		sb.WriteString("\n  ℹ️  No archived versions found for this project yet.\n")
		sb.WriteString("  👉 Run 'am git bundle' (backup only) or 'am git archive -f' to create one.\n")
		sb.WriteString("  👉 Press [b] or [Esc] to browse all archived projects.\n\n")
		return
	}

	maxRows := m.TermRows - 14
	if maxRows < 3 {
		maxRows = 3
	}
	start := 0
	if m.SelectedVer >= maxRows {
		start = m.SelectedVer - maxRows + 1
	}
	end := start + maxRows
	if end > len(repo.Versions) {
		end = len(repo.Versions)
	}

	for i := start; i < end; i++ {
		v := repo.Versions[i]
		cursor := "  "
		if i == m.SelectedVer {
			cursor = "👉"
		}
		latestTag := "        "
		if i == 0 {
			latestTag = ui.BoldGreen("[latest]")
		}
		size := formatArchiveBytes(fileSizeOrZero(v.BundlePath) + fileSizeOrZero(v.IgnoredPath))
		metaStr := ""
		if v.Meta != nil {
			metaStr = fmt.Sprintf("branch:%-10s commit:%s", v.Meta.Branch, v.Meta.HeadCommit)
		}
		ign := ""
		if v.IgnoredPath != "" {
			ign = " +ignored"
		}
		line := fmt.Sprintf("%s %s %s  %8s  %s%s", cursor, v.Timestamp, latestTag, size, metaStr, ign)
		if i == m.SelectedVer {
			sb.WriteString(ui.BoldCyan(line) + "\n")
		} else {
			sb.WriteString(line + "\n")
		}
	}

	if v := m.currentVersion(); v != nil && v.Meta != nil {
		sb.WriteString(div + "\n")
		var remotes []string
		for k, u := range v.Meta.GitRemotes {
			remotes = append(remotes, fmt.Sprintf("%s=%s", k, u))
		}
		sort.Strings(remotes)
		remoteStr := "(none)"
		if len(remotes) > 0 {
			remoteStr = strings.Join(remotes, ", ")
		}
		nodesStr := "(none)"
		if len(v.Meta.WorkspaceNodes) > 0 {
			nodesStr = strings.Join(v.Meta.WorkspaceNodes, ", ")
		}
		sb.WriteString(fmt.Sprintf(" 📋 Archived: %s  |  Nodes: %s  |  Remotes: %s\n",
			v.Meta.ArchivedAt, nodesStr, remoteStr))
	}
}

func formatLocalStatusBadge(status string) string {
	switch status {
	case "empty":
		return ui.Gray("[Empty Dir]")
	case "missing":
		return ui.Yellow("[Dir Missing]")
	case "non-empty":
		return ui.BoldRed("[⚠️ Non-Empty]")
	default:
		return ""
	}
}

func inspectLocalStatus(dir string) string {
	nonEmpty, err := isDirNonEmpty(dir)
	if err != nil {
		return "non-empty"
	}
	if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
		return "missing"
	}
	if nonEmpty {
		return "non-empty"
	}
	return "empty"
}

func collectVersionFiles(v archivedVersion) []string {
	var files []string
	for _, p := range []string{v.BundlePath, v.MetaPath, v.IgnoredPath} {
		if p != "" {
			if _, err := os.Stat(p); err == nil {
				files = append(files, p)
			}
		}
	}
	return files
}

func moveFilesToSystemTrash(folderPrefix string, files []string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	ts := time.Now().Format("20060102-150405")
	folderName := fmt.Sprintf("am-archive-%s-%s", folderPrefix, ts)

	var trashDir string
	switch runtime.GOOS {
	case "linux":
		trashFiles := filepath.Join(home, ".local/share/Trash/files")
		trashDir = filepath.Join(trashFiles, folderName)
		if err := os.MkdirAll(trashDir, 0755); err != nil {
			return "", err
		}
	default:
		trashDir = filepath.Join(home, ".Trash", folderName)
		if err := os.MkdirAll(trashDir, 0755); err != nil {
			return "", err
		}
	}

	for _, f := range files {
		dst := filepath.Join(trashDir, filepath.Base(f))
		if err := movePath(f, dst); err != nil {
			return "", err
		}
	}
	return trashDir, nil
}

func fileSizeOrZero(path string) int64 {
	if path == "" {
		return 0
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

func formatArchiveBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

type archTermController struct {
	savedState string
}

func setupArchiveTerminal() (*archTermController, error) {
	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	out, err := cmdGet.Output()
	if err != nil {
		return nil, fmt.Errorf("interactive TUI mode requires an interactive terminal (stdin/stdout must be a TTY)")
	}
	saved := strings.TrimSpace(string(out))

	cmdSet := exec.Command("stty", "cbreak", "-echo")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return nil, fmt.Errorf("failed to configure raw terminal mode: %w", err)
	}

	fmt.Print("\033[?1049h\033[?25l")
	return &archTermController{savedState: saved}, nil
}

func (tc *archTermController) restore() {
	fmt.Print("\033[?25h\033[?1049l")
	if tc.savedState != "" {
		args := strings.Fields(tc.savedState)
		if len(args) > 0 {
			cmdRestore := exec.Command("stty", args...)
			cmdRestore.Stdin = os.Stdin
			_ = cmdRestore.Run()
		}
	}
}

type archKeyType int

const (
	archKeyNone archKeyType = iota
	archKeyUp
	archKeyDown
	archKeyLeft
	archKeyRight
	archKeyEnter
	archKeyEsc
	archKeyBackspace
	archKeyTab
	archKeyCtrlC
	archKeyChar
)

type archKeyEvent struct {
	Type archKeyType
	Ch   rune
}

func readArchiveKeyEvent() archKeyEvent {
	buf := make([]byte, 16)
	n, err := os.Stdin.Read(buf)
	if err != nil || n == 0 {
		return archKeyEvent{Type: archKeyNone}
	}

	b := buf[0]
	switch b {
	case 3:
		return archKeyEvent{Type: archKeyCtrlC}
	case 10, 13:
		return archKeyEvent{Type: archKeyEnter}
	case 8, 127:
		return archKeyEvent{Type: archKeyBackspace}
	case 9:
		return archKeyEvent{Type: archKeyTab}
	case 27:
		if n >= 3 && buf[1] == '[' {
			switch buf[2] {
			case 'A':
				return archKeyEvent{Type: archKeyUp}
			case 'B':
				return archKeyEvent{Type: archKeyDown}
			case 'C':
				return archKeyEvent{Type: archKeyRight}
			case 'D':
				return archKeyEvent{Type: archKeyLeft}
			}
		}
		return archKeyEvent{Type: archKeyEsc}
	default:
		return archKeyEvent{Type: archKeyChar, Ch: rune(b)}
	}
}

func getArchiveTermSize() (int, int) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err == nil {
		fields := strings.Fields(string(out))
		if len(fields) >= 2 {
			rows, _ := strconv.Atoi(fields[0])
			cols, _ := strconv.Atoi(fields[1])
			if rows > 0 && cols > 0 {
				return rows, cols
			}
		}
	}
	return 24, 80
}
