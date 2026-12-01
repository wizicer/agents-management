package archive

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

// ArchiveOptions contains options for am git archive and am git bundle.
type ArchiveOptions struct {
	BackupOnly   bool // Create a bundle backup without removing local files (am git bundle).
	Force        bool // Skip cleanup confirmation (--force).
	IgnoreChecks bool // Bypass checks for uncleared remote workspaces and dirty local state (--ignore-checks).
	Purge        bool // Permanently delete repository contents instead of using system Trash (--purge).
	WithIgnored  bool // Also package ignored files (--with-ignored).
	DryRun       bool // Preview checks and planned operations only (--dry-run).
	RemoveDir    bool // Remove the empty workspace directory after archiving (--remove-dir).
}

// ArchiveMetadata describes the snapshot stored alongside a bundle.
type ArchiveMetadata struct {
	RelPath           string            `json:"rel_path"`
	Timestamp         string            `json:"timestamp"`
	ArchivedAt        string            `json:"archived_at"`
	HeadCommit        string            `json:"head_commit"`
	Branch            string            `json:"branch"`
	GitRemotes        map[string]string `json:"git_remotes,omitempty"`
	WorkspaceNodes    []string          `json:"workspace_nodes,omitempty"`
	DefaultNode       string            `json:"default_node,omitempty"`
	HasIgnored        bool              `json:"has_ignored,omitempty"`
	IgnoredFilesCount int               `json:"ignored_files_count,omitempty"`
}

// Manager coordinates Git repository archiving and restoration.
type Manager struct {
	Runner *runner.Runner
	WS     *workspace.Info
	Cfg    *config.Manager
}

// New creates an archive.Manager.
func New(r *runner.Runner, ws *workspace.Info, cfg *config.Manager) *Manager {
	return &Manager{
		Runner: r,
		WS:     ws,
		Cfg:    cfg,
	}
}

// ResolveArchiveRoot resolves the archive root, defaulting to ~/OneDrive/Backup/git.
func ResolveArchiveRoot() (string, error) {
	if envDir := strings.TrimSpace(os.Getenv("AM_ARCHIVE_DIR")); envDir != "" {
		return filepath.Clean(envDir), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("unable to determine user home directory: %w", err)
	}

	oneDrivePath := filepath.Join(home, "OneDrive")
	fi, err := os.Stat(oneDrivePath)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("OneDrive directory not found at %q.\n👉 Please configure/mount ~/OneDrive or set AM_ARCHIVE_DIR, then re-run", oneDrivePath)
	}

	return filepath.Join(oneDrivePath, "Backup", "git"), nil
}

// Archive checks preconditions, creates a Git bundle, and clears the workspace contents.
func (m *Manager) Archive(opts ArchiveOptions) error {
	if m.WS == nil || !m.WS.IsGitRepo {
		return fmt.Errorf("current directory is not a valid Git repository under ~/Works/")
	}

	archiveRoot, err := ResolveArchiveRoot()
	if err != nil {
		return err
	}

	// 1. Require at least one commit; an empty repository cannot produce a bundle.
	headCommit, err := gitOutput(m.WS.RepoRoot, "rev-parse", "--short", "HEAD")
	if err != nil {
		return fmt.Errorf("cannot archive an empty Git repository (0 commits); commit at least once or remove manually")
	}
	if firstHash := workspace.DetectFirstCommitHash(m.WS.RepoRoot); firstHash != "" {
		_ = m.Cfg.SetWorkspaceFirstCommitHash(m.WS.RelPath, firstHash)
	}

	// 2. Check associated remote nodes and local cleanliness only in archive mode.
	wsNodes, _ := m.Cfg.GetWorkspaceNodes(m.WS.RelPath)
	defaultNode, _ := m.Cfg.GetWorkspaceDefaultNode(m.WS.RelPath)
	associatedNodes := dedupeNodes(wsNodes, defaultNode)

	if !opts.BackupOnly && len(associatedNodes) > 0 {
		if !m.Runner.Quiet {
			fmt.Printf("🔍 Checking %d associated remote node(s) before archiving...\n", len(associatedNodes))
		}
		var remoteBlockers []string
		cmp := compare.New(m.Runner, m.WS, m.Cfg)
		for _, node := range associatedNodes {
			res := cmp.CompareNode(node)
			if blocker := remoteNodeBlocker(node, res); blocker != "" {
				remoteBlockers = append(remoteBlockers, blocker)
			}
		}

		if len(remoteBlockers) > 0 {
			if !opts.IgnoreChecks {
				var sb strings.Builder
				sb.WriteString("❌ Pre-flight check blocked archive — associated remote(s) not cleared:\n")
				for _, b := range remoteBlockers {
					sb.WriteString("   • " + b + "\n")
				}
				sb.WriteString("💡 Evacuate all associated remote nodes first, or pass '--ignore-checks' to bypass.")
				return fmt.Errorf("%s", sb.String())
			}
			if !m.Runner.Quiet {
				fmt.Printf("⚠️  [--ignore-checks] Ignoring %d remote pre-flight warning(s)...\n", len(remoteBlockers))
			}
		}
	}

	// 3. Check local uncommitted changes and untracked files.
	statusOut, err := gitOutput(m.WS.RepoRoot, "status", "--porcelain")
	if err == nil && statusOut != "" {
		if opts.BackupOnly {
			if !m.Runner.Quiet {
				fmt.Println("ℹ️  Note: uncommitted/untracked changes exist locally (git bundle only snapshots committed history).")
			}
		} else if !opts.IgnoreChecks {
			return fmt.Errorf("❌ Local workspace has uncommitted or untracked changes:\n%s\n💡 Commit/clean changes first, use 'am git bundle' for non-destructive backup, or pass '--ignore-checks' to bypass.", indentLines(statusOut, "   "))
		} else if !m.Runner.Quiet {
			fmt.Println("⚠️  [--ignore-checks] Proceeding despite uncommitted/untracked local changes (NOT included in bundle)...")
		}
	}

	// 4. Discover ignored files.
	ignoredFiles := listIgnoredFiles(m.WS.RepoRoot)
	if !opts.BackupOnly && len(ignoredFiles) > 0 && opts.Purge && !opts.WithIgnored && !opts.DryRun && !opts.IgnoreChecks {
		return fmt.Errorf("❌ Local workspace contains %d gitignored file(s) and '--purge' would permanently delete them without backup.\n💡 Pass '--with-ignored' to pack them alongside the bundle, or '--ignore-checks' to confirm permanent deletion.", len(ignoredFiles))
	}

	ts := time.Now().Format("20060102-150405")
	destDir := filepath.Join(archiveRoot, filepath.FromSlash(m.WS.RelPath))
	bundlePath := filepath.Join(destDir, ts+".bundle")
	metaPath := filepath.Join(destDir, ts+".archive.json")
	ignoredPath := filepath.Join(destDir, ts+".ignored.tar.gz")

	if opts.DryRun {
		modeLabel := "Archive"
		if opts.BackupOnly {
			modeLabel = "Bundle (Backup)"
		}
		fmt.Printf("🔍 [DRY-RUN] %s plan for %s:\n", modeLabel, ui.Bold(m.WS.RelPath))
		fmt.Printf("   • Bundle target:  %s\n", bundlePath)
		fmt.Printf("   • Metadata file:  %s\n", metaPath)
		if opts.WithIgnored && len(ignoredFiles) > 0 {
			fmt.Printf("   • Ignored tar.gz: %s (%d file(s))\n", ignoredPath, len(ignoredFiles))
		} else if len(ignoredFiles) > 0 {
			fmt.Printf("   • Ignored files:  %d file(s) (skipped; pass --with-ignored to include)\n", len(ignoredFiles))
		}
		if estBytes := estimateGitBundleBytes(m.Runner, m.WS.RepoRoot); estBytes > 0 {
			fmt.Printf("   • Estimated size: ~%s (bundle)\n", formatArchiveBytes(estBytes))
		}
		if opts.BackupOnly {
			fmt.Printf("   • Local cleanup:  NONE (backup only; local directory untouched)\n")
		} else if opts.Purge {
			fmt.Printf("   • Local cleanup:  PERMANENTLY PURGE contents inside %s (empty directory preserved)\n", m.WS.RepoRoot)
		} else {
			fmt.Printf("   • Local cleanup:  Move contents inside %s to System Trash (empty directory preserved)\n", m.WS.RepoRoot)
		}
		return nil
	}

	// 4.5. Archive clears local files; require confirmation unless forced, defaulting to No.
	if !opts.BackupOnly && !opts.Force {
		fi, statErr := os.Stdin.Stat()
		if statErr != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
			return fmt.Errorf("archive will delete local contents inside %q; pass '-f' to confirm in non-interactive mode (or use 'am git bundle' for backup only)", m.WS.RepoRoot)
		}
		cleanupAction := "move local contents to System Trash"
		if opts.Purge {
			cleanupAction = ui.BoldRed("PERMANENTLY PURGE local contents")
		}
		estStr := ""
		if estBytes := estimateGitBundleBytes(m.Runner, m.WS.RepoRoot); estBytes > 0 {
			estStr = fmt.Sprintf(" (estimated size: ~%s)", formatArchiveBytes(estBytes))
		}
		dirNote := fmt.Sprintf("(preserving empty %s)", m.WS.RepoRoot)
		if opts.RemoveDir {
			dirNote = fmt.Sprintf("and remove %s", m.WS.RepoRoot)
		}
		fmt.Printf("⚠️  Archive will create bundle at %s%s and %s %s.\n", bundlePath, estStr, cleanupAction, dirNote)
		fmt.Print("Proceed with archive? [y/N]: ")
		reader := bufio.NewReader(os.Stdin)
		answer, _ := reader.ReadString('\n')
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" {
			return fmt.Errorf("archive aborted by user (default: No)")
		}
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("failed to create archive directory %q: %w", destDir, err)
	}

	// 5. Create and verify a temporary bundle, then rename it atomically.
	tmpBundle := filepath.Join(destDir, fmt.Sprintf(".tmp-%s.bundle", ts))
	defer os.Remove(tmpBundle)

	if !m.Runner.Quiet {
		fmt.Printf("📦 Creating Git bundle (%s)...\n", bundlePath)
	}
	if err := runGit(m.WS.RepoRoot, "bundle", "create", tmpBundle, "--all"); err != nil {
		return fmt.Errorf("failed to create git bundle: %w", err)
	}
	if err := runGit(m.WS.RepoRoot, "bundle", "verify", tmpBundle); err != nil {
		return fmt.Errorf("git bundle verification failed (local repo untouched): %w", err)
	}
	if err := os.Rename(tmpBundle, bundlePath); err != nil {
		return fmt.Errorf("failed to finalize bundle file: %w", err)
	}

	// 6. Optionally package ignored files.
	hasIgnored := false
	if opts.WithIgnored && len(ignoredFiles) > 0 {
		if !m.Runner.Quiet {
			fmt.Printf("🗜️  Packing %d gitignored file(s) into %s...\n", len(ignoredFiles), ignoredPath)
		}
		if err := packIgnoredTarGz(m.WS.RepoRoot, ignoredFiles, ignoredPath); err != nil {
			return fmt.Errorf("failed to pack ignored files: %w", err)
		}
		hasIgnored = true
	}

	// 7. Write JSON metadata.
	meta := ArchiveMetadata{
		RelPath:           m.WS.RelPath,
		Timestamp:         ts,
		ArchivedAt:        time.Now().Format(time.RFC3339),
		HeadCommit:        headCommit,
		Branch:            m.WS.Branch,
		GitRemotes:        readGitRemotes(m.WS.RepoRoot),
		WorkspaceNodes:    wsNodes,
		DefaultNode:       defaultNode,
		HasIgnored:        hasIgnored,
		IgnoredFilesCount: len(ignoredFiles),
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal archive metadata: %w", err)
	}
	if err := os.WriteFile(metaPath, metaBytes, 0644); err != nil {
		return fmt.Errorf("failed to write archive metadata %q: %w", metaPath, err)
	}

	if opts.BackupOnly {
		if !m.Runner.Quiet {
			sizeTag := ""
			if st, sErr := os.Stat(bundlePath); sErr == nil {
				sizeTag = fmt.Sprintf(" (%s)", formatArchiveBytes(st.Size()))
			}
			fmt.Printf("✅ Bundled (backup only) %s -> %s%s\n", ui.BoldCyan(m.WS.RelPath), bundlePath, sizeTag)
		}
		return nil
	}

	// 8. Clear the workspace contents while preserving the empty project directory.
	if opts.Purge {
		if !m.Runner.Quiet {
			fmt.Printf("🔥 Purging contents inside %s (preserving empty directory)...\n", m.WS.RepoRoot)
		}
		if err := clearDirContents(m.WS.RepoRoot); err != nil {
			return fmt.Errorf("bundle saved at %s, but failed to purge local directory: %w", bundlePath, err)
		}
	} else {
		if !m.Runner.Quiet {
			fmt.Printf("🗑️  Moving contents inside %s to System Trash (preserving empty directory)...\n", m.WS.RepoRoot)
		}
		trashDest, err := moveContentsToSystemTrash(m.WS.RepoRoot, ts)
		if err != nil {
			return fmt.Errorf("bundle saved at %s, but failed to move contents to Trash: %w", bundlePath, err)
		}
		if !m.Runner.Quiet && trashDest != "" {
			fmt.Printf("   Moved to Trash: %s\n", trashDest)
		}
	}

	if opts.RemoveDir {
		if err := os.Remove(m.WS.RepoRoot); err != nil {
			return fmt.Errorf("bundle saved at %s, but failed to remove empty directory %q: %w", bundlePath, m.WS.RepoRoot, err)
		}
		if !m.Runner.Quiet {
			fmt.Printf("   Removed empty directory: %s\n", m.WS.RepoRoot)
		}
	}

	// 9. Clear active node associations, which are backed up in the archive metadata.
	_ = m.Cfg.ClearWorkspaceDefaultNode(m.WS.RelPath)
	for _, n := range wsNodes {
		_ = m.Cfg.RemoveWorkspaceNode(m.WS.RelPath, n)
	}

	if !m.Runner.Quiet {
		sizeTag := ""
		if st, sErr := os.Stat(bundlePath); sErr == nil {
			sizeTag = fmt.Sprintf(" (%s)", formatArchiveBytes(st.Size()))
		}
		fmt.Printf("✅ Archived %s -> %s%s\n", ui.BoldCyan(m.WS.RelPath), bundlePath, sizeTag)
	}
	return nil
}

func estimateGitBundleBytes(r *runner.Runner, repoRoot string) int64 {
	res, err := r.RunLocal(repoRoot, "git", "count-objects", "-v")
	if err != nil {
		return 0
	}
	return parseGitCountObjectsBytes(res.Stdout)
}

func parseGitCountObjectsBytes(raw string) int64 {
	var totalKiB int64
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) != 2 {
			continue
		}
		if fields[0] == "size:" || fields[0] == "size-pack:" {
			if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil && kb > 0 {
				totalKiB += kb
			}
		}
	}
	return totalKiB * 1024
}

// clearDirContents removes all children of dir while preserving dir itself.
func clearDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		p := filepath.Join(dir, entry.Name())
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// moveContentsToSystemTrash moves dir's contents into a timestamped Trash directory.
func moveContentsToSystemTrash(dir, ts string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return "", nil
	}

	repoName := filepath.Base(dir)
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	switch runtime.GOOS {
	case "darwin":
		trashFolder := filepath.Join(home, ".Trash", fmt.Sprintf("%s-%s", repoName, ts))
		if err := os.MkdirAll(trashFolder, 0755); err != nil {
			return "", err
		}
		for _, entry := range entries {
			src := filepath.Join(dir, entry.Name())
			dst := filepath.Join(trashFolder, entry.Name())
			if err := movePath(src, dst); err != nil {
				return "", err
			}
		}
		return trashFolder, nil

	case "linux":
		trashFiles := filepath.Join(home, ".local/share/Trash/files")
		trashInfo := filepath.Join(home, ".local/share/Trash/info")
		if err := os.MkdirAll(trashFiles, 0755); err != nil {
			return "", err
		}
		_ = os.MkdirAll(trashInfo, 0755)
		trashFolderName := fmt.Sprintf("%s-%s", repoName, ts)
		trashFolder := filepath.Join(trashFiles, trashFolderName)
		if err := os.MkdirAll(trashFolder, 0755); err != nil {
			return "", err
		}
		for _, entry := range entries {
			src := filepath.Join(dir, entry.Name())
			dst := filepath.Join(trashFolder, entry.Name())
			if err := movePath(src, dst); err != nil {
				return "", err
			}
		}
		infoContent := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n", dir, time.Now().Format("2006-01-02T15:04:05"))
		_ = os.WriteFile(filepath.Join(trashInfo, trashFolderName+".trashinfo"), []byte(infoContent), 0644)
		return trashFolder, nil

	default:
		// Fall back to the user's .Trash directory on Windows and other platforms.
		trashFolder := filepath.Join(home, ".Trash", fmt.Sprintf("%s-%s", repoName, ts))
		if err := os.MkdirAll(trashFolder, 0755); err != nil {
			return "", err
		}
		for _, entry := range entries {
			src := filepath.Join(dir, entry.Name())
			dst := filepath.Join(trashFolder, entry.Name())
			if err := movePath(src, dst); err != nil {
				return "", err
			}
		}
		return trashFolder, nil
	}
}

func movePath(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Fall back to mv when crossing filesystem boundaries.
	cmd := exec.Command("mv", src, dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("mv %q -> %q failed: %w (%s)", src, dst, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func packIgnoredTarGz(repoRoot string, relFiles []string, outPath string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gw := gzip.NewWriter(f)
	defer gw.Close()

	tw := tar.NewWriter(gw)
	defer tw.Close()

	for _, rel := range relFiles {
		absPath := filepath.Join(repoRoot, filepath.FromSlash(rel))
		info, err := os.Lstat(absPath)
		if err != nil {
			continue
		}

		// Recursively walk directory entries that git ls-files returns with a trailing slash.
		if info.IsDir() {
			_ = filepath.Walk(absPath, func(p string, fi os.FileInfo, wErr error) error {
				if wErr != nil || fi == nil || fi.IsDir() {
					return nil
				}
				subRel, rErr := filepath.Rel(repoRoot, p)
				if rErr != nil {
					return nil
				}
				return writeTarEntry(tw, p, filepath.ToSlash(subRel), fi)
			})
			continue
		}

		if err := writeTarEntry(tw, absPath, filepath.ToSlash(rel), info); err != nil {
			return err
		}
	}

	return nil
}

func writeTarEntry(tw *tar.Writer, absPath, tarName string, info os.FileInfo) error {
	var linkTarget string
	if info.Mode()&os.ModeSymlink != 0 {
		linkTarget, _ = os.Readlink(absPath)
	}
	hdr, err := tar.FileInfoHeader(info, linkTarget)
	if err != nil {
		return err
	}
	hdr.Name = tarName
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		src, err := os.Open(absPath)
		if err != nil {
			return err
		}
		defer src.Close()
		if _, err := io.Copy(tw, src); err != nil {
			return err
		}
	}
	return nil
}

func listIgnoredFiles(repoRoot string) []string {
	cmd := exec.Command("git", "-C", repoRoot, "ls-files", "--others", "-i", "--exclude-standard", "--directory", "-z")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var res []string
	for _, part := range bytes.Split(out, []byte{0}) {
		s := strings.TrimSpace(string(part))
		if s != "" {
			res = append(res, s)
		}
	}
	return res
}

func readGitRemotes(repoRoot string) map[string]string {
	out, err := gitOutput(repoRoot, "remote", "-v")
	if err != nil || out == "" {
		return nil
	}
	res := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			name, url := fields[0], fields[1]
			if _, exists := res[name]; !exists {
				res[name] = url
			}
		}
	}
	return res
}

func dedupeNodes(nodes []string, extra string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, n := range nodes {
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if extra != "" && !seen[extra] {
		out = append(out, extra)
	}
	return out
}

func gitOutput(repoRoot string, args ...string) (string, error) {
	fullArgs := append([]string{"-C", repoRoot}, args...)
	cmd := exec.Command("git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

func runGit(repoRoot string, args ...string) error {
	fullArgs := append([]string{"-C", repoRoot}, args...)
	cmd := exec.Command("git", fullArgs...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func indentLines(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// remoteNodeBlocker checks whether an associated remote node prevents archiving.
// A reachable node whose remote workspace does not exist (e.g. already evacuated) is treated as cleared.
func remoteNodeBlocker(node string, res *compare.NodeCompareResult) string {
	if res == nil {
		return fmt.Sprintf("node %q unreachable (empty comparison result)", node)
	}
	if !res.WorkspaceExists && strings.Contains(res.ErrorMessage, "remote workspace does not exist") {
		return ""
	}
	if res.ErrorMessage != "" {
		return fmt.Sprintf("node %q unreachable (%s)", node, res.ErrorMessage)
	}
	if res.WorkspaceExists {
		return fmt.Sprintf("workspace still exists on %q (%s) -> run 'am git evac %s' first", node, res.RemotePath, node)
	}
	return ""
}
