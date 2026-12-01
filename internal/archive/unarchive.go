package archive

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"agents_management/internal/config"
	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

// UnarchiveOptions contains options for am git unarchive.
type UnarchiveOptions struct {
	TargetRelPath string // Optional workspace-relative path; infer it from the current directory when empty.
	From          string // Snapshot timestamp to restore; default to the latest.
	ListOnly      bool   // List available archive versions only (--list).
	DeleteBundle  bool   // Delete the archive snapshot after successful restoration (--delete-bundle).
	Force         bool   // Clear and overwrite a non-empty target directory (--force).
	DryRun        bool   // Preview the restore plan only (--dry-run).
}

type archivedVersion struct {
	Timestamp   string
	BundlePath  string
	MetaPath    string
	IgnoredPath string
	Meta        *ArchiveMetadata
}

// Unarchive restores the repository, branches, remotes, and workspace node settings.
func (m *Manager) Unarchive(opts UnarchiveOptions) error {
	archiveRoot, err := ResolveArchiveRoot()
	if err != nil {
		return err
	}

	if opts.ListOnly && opts.TargetRelPath == "" && (m.WS == nil || m.WS.RelPath == "") {
		return listAllArchives(archiveRoot)
	}

	relPath, destDir, err := m.resolveUnarchiveTarget(opts.TargetRelPath)
	if err != nil {
		if opts.ListOnly {
			return listAllArchives(archiveRoot)
		}
		return err
	}

	repoArchiveDir := filepath.Join(archiveRoot, filepath.FromSlash(relPath))
	versions, err := scanArchivedVersions(repoArchiveDir)
	if err != nil {
		if histDir, histVersions, histFrom, hErr := findHistoricalArchives(m.Cfg, archiveRoot, relPath); hErr == nil && len(histVersions) > 0 {
			fmt.Printf("🕰️  Found archives at historical path %s (moved to %s)\n", ui.Yellow(histFrom), ui.Green(relPath))
			repoArchiveDir = histDir
			versions = histVersions
			err = nil
		}
	}
	if err != nil {
		if opts.ListOnly {
			return listAllArchives(archiveRoot)
		}
		return fmt.Errorf("no archives found for %q in %s: %w", relPath, repoArchiveDir, err)
	}

	if opts.ListOnly {
		return printRepoVersions(relPath, versions)
	}

	// 1. Select a snapshot timestamp, defaulting to the latest.
	var chosen archivedVersion
	if opts.From != "" {
		found := false
		for _, v := range versions {
			if v.Timestamp == opts.From {
				chosen = v
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("archived version %q not found for %q (run 'am git unarchive -l' to inspect available timestamps)", opts.From, relPath)
		}
	} else {
		chosen = versions[0] // Timestamps are sorted newest first.
	}

	// 2. Verify bundle integrity.
	if !m.Runner.Quiet {
		fmt.Printf("🔍 Verifying bundle %s...\n", chosen.BundlePath)
	}
	if err := verifyBundleStandalone(chosen.BundlePath); err != nil {
		return fmt.Errorf("bundle verification failed for %q: %w", chosen.BundlePath, err)
	}

	// 3. Check the target directory; a non-empty target requires --force.
	nonEmpty, err := isDirNonEmpty(destDir)
	if err != nil {
		return err
	}
	if nonEmpty && !opts.Force {
		return fmt.Errorf("destination directory %q is not empty.\n💡 Move/clean its contents first, or pass '-f' to overwrite", destDir)
	}

	if opts.DryRun {
		fmt.Printf("🔍 [DRY-RUN] Unarchive plan for %s:\n", ui.Bold(relPath))
		fmt.Printf("   • Bundle source:  %s (timestamp: %s)\n", chosen.BundlePath, chosen.Timestamp)
		fmt.Printf("   • Destination:    %s\n", destDir)
		if chosen.IgnoredPath != "" {
			fmt.Printf("   • Ignored tar.gz: %s (will be extracted)\n", chosen.IgnoredPath)
		}
		if opts.DeleteBundle {
			fmt.Printf("   • Post-action:    Delete archived snapshot after restore\n")
		}
		return nil
	}

	if nonEmpty && opts.Force {
		if !m.Runner.Quiet {
			fmt.Printf("⚠️  [FORCE] Clearing existing contents in %s...\n", destDir)
		}
		if err := clearDirContents(destDir); err != nil {
			return fmt.Errorf("failed to clear destination directory %q: %w", destDir, err)
		}
	} else {
		if err := os.MkdirAll(destDir, 0755); err != nil {
			return fmt.Errorf("failed to create destination directory %q: %w", destDir, err)
		}
	}

	// 4. Restore by cloning the bundle.
	if !m.Runner.Quiet {
		fmt.Printf("📦 Restoring %s from %s...\n", ui.BoldCyan(relPath), filepath.Base(chosen.BundlePath))
	}
	cloneCmd := exec.Command("git", "clone", chosen.BundlePath, destDir)
	if out, err := cloneCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git clone from bundle failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	// 5. Restore all branches, the original branch, and Git remotes.
	restoreBundledBranches(destDir)
	if chosen.Meta != nil {
		if chosen.Meta.Branch != "" && chosen.Meta.Branch != "HEAD" {
			_ = runGit(destDir, "checkout", chosen.Meta.Branch)
		}
		restoreGitRemotes(destDir, chosen.Meta.GitRemotes)
	} else {
		_ = runGit(destDir, "remote", "remove", "origin")
	}

	// 6. Restore ignored files if a companion archive exists.
	if chosen.IgnoredPath != "" {
		if !m.Runner.Quiet {
			fmt.Printf("🗜️  Restoring ignored files from %s...\n", filepath.Base(chosen.IgnoredPath))
		}
		if err := unpackTarGz(chosen.IgnoredPath, destDir); err != nil {
			return fmt.Errorf("git repo restored, but failed to extract ignored files: %w", err)
		}
	}

	// 7. Restore workspace node associations.
	if chosen.Meta != nil && m.Cfg != nil {
		for _, n := range chosen.Meta.WorkspaceNodes {
			_ = m.Cfg.AddWorkspaceNode(relPath, n)
		}
		if chosen.Meta.DefaultNode != "" {
			_ = m.Cfg.SetWorkspaceDefaultNode(relPath, chosen.Meta.DefaultNode)
		}
	}

	// 8. Optionally delete the restored snapshot.
	if opts.DeleteBundle {
		_ = os.Remove(chosen.BundlePath)
		if chosen.MetaPath != "" {
			_ = os.Remove(chosen.MetaPath)
		}
		if chosen.IgnoredPath != "" {
			_ = os.Remove(chosen.IgnoredPath)
		}
		pruneEmptyParents(repoArchiveDir, archiveRoot)
	}

	if !m.Runner.Quiet {
		fmt.Printf("✅ Unarchived %s -> %s (version: %s)\n", ui.BoldCyan(relPath), destDir, chosen.Timestamp)
	}
	return nil
}

func (m *Manager) resolveUnarchiveTarget(targetRelPath string) (string, string, error) {
	worksRoot, err := workspace.GetWorksRoot()
	if err != nil {
		return "", "", err
	}

	if strings.TrimSpace(targetRelPath) != "" {
		clean := strings.Trim(filepath.ToSlash(filepath.Clean(targetRelPath)), "/")
		if clean == "" || clean == "." || strings.HasPrefix(clean, "..") {
			return "", "", fmt.Errorf("invalid target workspace path: %q", targetRelPath)
		}
		return clean, filepath.Join(worksRoot, filepath.FromSlash(clean)), nil
	}

	if m.WS != nil && m.WS.RelPath != "" {
		return m.WS.RelPath, m.WS.RepoRoot, nil
	}

	return "", "", fmt.Errorf("cannot determine target workspace; run inside the target directory under ~/Works/ or pass <rel-path>")
}

func scanArchivedVersions(repoArchiveDir string) ([]archivedVersion, error) {
	entries, err := os.ReadDir(repoArchiveDir)
	if err != nil {
		return nil, err
	}

	var versions []archivedVersion
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".bundle") || strings.HasPrefix(entry.Name(), ".tmp-") {
			continue
		}
		ts := strings.TrimSuffix(entry.Name(), ".bundle")
		v := archivedVersion{
			Timestamp:  ts,
			BundlePath: filepath.Join(repoArchiveDir, entry.Name()),
		}

		metaPath := filepath.Join(repoArchiveDir, ts+".archive.json")
		if data, err := os.ReadFile(metaPath); err == nil {
			var meta ArchiveMetadata
			if json.Unmarshal(data, &meta) == nil {
				v.Meta = &meta
				v.MetaPath = metaPath
			}
		}

		ignoredPath := filepath.Join(repoArchiveDir, ts+".ignored.tar.gz")
		if fi, err := os.Stat(ignoredPath); err == nil && !fi.IsDir() {
			v.IgnoredPath = ignoredPath
		}

		versions = append(versions, v)
	}

	if len(versions) == 0 {
		return nil, fmt.Errorf("no .bundle files found")
	}

	// Sort timestamps descending; their YYYYMMDD-HHMMSS format preserves chronological order.
	sort.Slice(versions, func(i, j int) bool {
		return versions[i].Timestamp > versions[j].Timestamp
	})

	return versions, nil
}

func listAllArchives(archiveRoot string) error {
	if _, err := os.Stat(archiveRoot); err != nil {
		fmt.Printf("ℹ️  No archived repositories found in %s.\n", archiveRoot)
		return nil
	}

	grouped := make(map[string][]archivedVersion)
	_ = filepath.Walk(archiveRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || !info.IsDir() {
			return nil
		}
		versions, vErr := scanArchivedVersions(path)
		if vErr == nil && len(versions) > 0 {
			rel, rErr := filepath.Rel(archiveRoot, path)
			if rErr == nil {
				grouped[filepath.ToSlash(rel)] = versions
			}
		}
		return nil
	})

	if len(grouped) == 0 {
		fmt.Printf("ℹ️  No archived repositories found in %s.\n", archiveRoot)
		return nil
	}

	var keys []string
	for k := range grouped {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fmt.Printf("🗄️  Archived Git Repositories (%s):\n\n", archiveRoot)
	for _, k := range keys {
		vs := grouped[k]
		latest := vs[0]
		extra := ""
		if latest.Meta != nil {
			extra = fmt.Sprintf("branch: %s, commit: %s", latest.Meta.Branch, latest.Meta.HeadCommit)
			if latest.IgnoredPath != "" {
				extra += ", +ignored"
			}
		}
		fmt.Printf("  • %s  (%d version(s), latest: %s", ui.BoldCyan(k), len(vs), ui.Bold(latest.Timestamp))
		if extra != "" {
			fmt.Printf(" · %s", extra)
		}
		fmt.Println(")")
	}
	fmt.Println("\n💡 Tip: Run 'am git unarchive <rel-path>' to restore the latest version.")
	return nil
}

func printRepoVersions(relPath string, versions []archivedVersion) error {
	fmt.Printf("🗄️  Archived versions for %s (%d total):\n\n", ui.BoldCyan(relPath), len(versions))
	for i, v := range versions {
		tag := ""
		if i == 0 {
			tag = ui.BoldGreen(" [latest]")
		}
		details := ""
		if v.Meta != nil {
			details = fmt.Sprintf("branch: %s, commit: %s", v.Meta.Branch, v.Meta.HeadCommit)
		}
		if v.IgnoredPath != "" {
			if details != "" {
				details += ", "
			}
			details += "+ignored"
		}
		fmt.Printf("  • %s%s", ui.Bold(v.Timestamp), tag)
		if details != "" {
			fmt.Printf("  (%s)", details)
		}
		fmt.Println()
	}
	fmt.Printf("\n💡 Tip: Run 'am git unarchive %s' for latest, or '--from <timestamp>' for a specific version.\n", relPath)
	return nil
}

func verifyBundleStandalone(bundlePath string) error {
	// git bundle verify requires a Git context when run outside an existing repository.
	// Use a temporary empty repository so verification is independent of the environment.
	tmpRepo, err := os.MkdirTemp("", "am-bundle-verify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpRepo)

	if err := exec.Command("git", "init", "--bare", tmpRepo).Run(); err != nil {
		return err
	}
	cmd := exec.Command("git", "-C", tmpRepo, "bundle", "verify", bundlePath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func restoreBundledBranches(repoRoot string) {
	out, err := gitOutput(repoRoot, "for-each-ref", "--format=%(refname:short)", "refs/remotes/origin/")
	if err != nil || out == "" {
		return
	}
	for _, ref := range strings.Split(out, "\n") {
		ref = strings.TrimSpace(ref)
		if ref == "" || ref == "origin/HEAD" || !strings.HasPrefix(ref, "origin/") {
			continue
		}
		localName := strings.TrimPrefix(ref, "origin/")
		if err := runGit(repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+localName); err != nil {
			_ = runGit(repoRoot, "branch", localName, ref)
		}
	}
}

func restoreGitRemotes(repoRoot string, remotes map[string]string) {
	_ = runGit(repoRoot, "remote", "remove", "origin")
	for name, url := range remotes {
		if name != "" && url != "" {
			_ = runGit(repoRoot, "remote", "add", name, url)
		}
	}
}

func isDirNonEmpty(dir string) (bool, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("destination %q exists and is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) > 0, nil
}

func unpackTarGz(tarGzPath, destDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	cleanDest := filepath.Clean(destDir)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		targetPath := filepath.Join(cleanDest, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(targetPath), cleanDest+string(os.PathSeparator)) && filepath.Clean(targetPath) != cleanDest {
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, os.FileMode(hdr.Mode)); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return err
			}
			_ = os.Remove(targetPath)
			if err := os.Symlink(hdr.Linkname, targetPath); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
				return err
			}
			outFile, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
			if err != nil {
				return err
			}
			if _, err := io.Copy(outFile, tr); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		}
	}
	return nil
}

func pruneEmptyParents(dir, stopAt string) {
	cleanStop := filepath.Clean(stopAt)
	curr := filepath.Clean(dir)
	for curr != cleanStop && strings.HasPrefix(curr, cleanStop+string(os.PathSeparator)) {
		entries, err := os.ReadDir(curr)
		if err != nil || len(entries) > 0 {
			break
		}
		_ = os.Remove(curr)
		curr = filepath.Dir(curr)
	}
}

// MoveRepoBackups moves archive directories with a workspace, safely merging an existing target.
func MoveRepoBackups(oldRel, newRel string) (int, error) {
	oldKey := filepath.ToSlash(strings.TrimSpace(oldRel))
	newKey := filepath.ToSlash(strings.TrimSpace(newRel))
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return 0, nil
	}

	archiveRoot, err := ResolveArchiveRoot()
	if err != nil {
		return 0, err
	}
	oldDir := filepath.Join(archiveRoot, filepath.FromSlash(oldKey))
	entries, err := os.ReadDir(oldDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}

	newDir := filepath.Join(archiveRoot, filepath.FromSlash(newKey))
	if err := os.MkdirAll(newDir, 0755); err != nil {
		return 0, err
	}

	moved := 0
	for _, e := range entries {
		src := filepath.Join(oldDir, e.Name())
		dst := filepath.Join(newDir, e.Name())
		if _, sErr := os.Stat(dst); sErr == nil {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return moved, err
		}
		moved++
	}

	if rem, rErr := os.ReadDir(oldDir); rErr == nil && len(rem) == 0 {
		_ = os.Remove(oldDir)
		pruneEmptyParents(filepath.Dir(oldDir), archiveRoot)
	}
	return moved, nil
}

func findHistoricalArchives(cfg *config.Manager, archiveRoot, currentRel string) (string, []archivedVersion, string, error) {
	if cfg == nil {
		return "", nil, "", fmt.Errorf("no config manager")
	}
	ancestors, err := cfg.FindHistoricalPathsFor(currentRel)
	if err != nil {
		return "", nil, "", err
	}
	for _, anc := range ancestors {
		dir := filepath.Join(archiveRoot, filepath.FromSlash(anc.From))
		if versions, sErr := scanArchivedVersions(dir); sErr == nil && len(versions) > 0 {
			return dir, versions, anc.From, nil
		}
	}
	return "", nil, "", fmt.Errorf("no historical archives found")
}
