package file

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/untracked"
	"agents_management/internal/workspace"
)

// SyncOptions configures a one-way transfer, independent of Git state.
type SyncOptions struct {
	Direction      string
	Node           string
	Paths          []string
	Proto          string
	MaxSize        string
	SkipLarge      bool
	Force          bool
	DryRun         bool
	FollowSymlinks bool
}

type FileInfo struct {
	RelPath   string
	SizeBytes int64
}

type FileManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

func New(r *runner.Runner, ws *workspace.Info) *FileManager {
	return &FileManager{Runner: r, WS: ws}
}

func (m *FileManager) Sync(opts SyncOptions) error {
	if opts.Direction != "push" && opts.Direction != "pull" {
		return fmt.Errorf("invalid direction %q: must be 'push' or 'pull'", opts.Direction)
	}
	if opts.Node == "" || strings.HasPrefix(opts.Node, "-") || strings.ContainsAny(opts.Node, "\x00\r\n") {
		return fmt.Errorf("invalid node %q", opts.Node)
	}
	if opts.Proto == "" {
		opts.Proto = "rsync"
	}
	if opts.Proto != "rsync" && opts.Proto != "tar" {
		return fmt.Errorf("unsupported protocol %q: must be 'rsync' or 'tar'", opts.Proto)
	}
	patterns, err := m.normalizeTargetPaths(opts.Paths)
	if err != nil {
		return err
	}
	var maxBytes int64
	if !opts.Force {
		maxBytes, err = untracked.ParseByteSize(opts.MaxSize)
		if err != nil {
			return fmt.Errorf("invalid --max-size: %w", err)
		}
	}
	env, err := m.Runner.DetectNodeEnv(opts.Node)
	if err != nil {
		return err
	}
	var entries []scanEntry
	if opts.Direction == "push" {
		entries, err = scanLocal(m.WS.RepoRoot, opts.FollowSymlinks, scanRoots(patterns)...)
	} else {
		entries, err = m.scanRemote(opts, env)
	}
	if err != nil {
		return err
	}
	files, err := selectFiles(entries, patterns)
	if err != nil {
		return err
	}
	var eligible []FileInfo
	var total int64
	blocked := false
	for _, f := range files {
		if maxBytes > 0 && f.SizeBytes > maxBytes {
			fmt.Fprintf(os.Stderr, "Oversized: %q — %s (%d bytes), limit %s\n", f.RelPath, untracked.FormatBytes(f.SizeBytes), f.SizeBytes, opts.MaxSize)
			if !opts.SkipLarge {
				blocked = true
			}
			continue
		}
		eligible = append(eligible, f)
		total += f.SizeBytes
	}
	if blocked {
		return fmt.Errorf("size limit exceeded; use -m <size>, -m0, -f, or --skip-large")
	}
	if !m.Runner.Quiet || opts.DryRun {
		label := "Transfer"
		if opts.DryRun {
			label = "[DRY-RUN]"
		}
		fmt.Printf("%s %s: %d file(s), %s (%d bytes), node %s, workspace %s, protocol %s\n", label, opts.Direction, len(eligible), untracked.FormatBytes(total), total, opts.Node, m.WS.RelPath, opts.Proto)
		const maxPreviewFiles = 20
		for i, f := range eligible {
			if i >= maxPreviewFiles {
				fmt.Printf("  ... and %d more file(s)\n", len(eligible)-maxPreviewFiles)
				break
			}
			fmt.Printf("  %q — %s (%d bytes)\n", f.RelPath, untracked.FormatBytes(f.SizeBytes), f.SizeBytes)
		}
	}
	if opts.DryRun || len(eligible) == 0 {
		return nil
	}
	if err := m.transfer(opts, env, eligible); err != nil {
		return err
	}
	if !m.Runner.Quiet {
		fmt.Printf("Completed %s: %d file(s), %s (%d bytes).\n", opts.Direction, len(eligible), untracked.FormatBytes(total), total)
	}
	return nil
}

func HasWildcard(p string) bool { return strings.ContainsAny(p, "*?[") }

func metadataPath(p string) bool {
	for _, component := range strings.Split(p, "/") {
		if strings.EqualFold(component, ".git") {
			return true
		}
	}
	return false
}

// scanRoots limits enumeration to the fixed prefix of each requested pattern.
func scanRoots(patterns []string) []string {
	seen := map[string]bool{}
	var roots []string
	for _, pattern := range patterns {
		root := pattern
		if i := strings.IndexAny(pattern, "*?["); i >= 0 {
			prefix := pattern[:i]
			root = path.Dir(prefix + "placeholder")
		}
		if !seen[root] {
			seen[root] = true
			roots = append(roots, root)
		}
	}
	return roots
}

func safeRelative(p string) bool {
	return p != "" && !path.IsAbs(p) && p != ".." && !strings.HasPrefix(p, "../") && !strings.ContainsAny(p, "\x00\r\n\\:") && path.Clean(p) == p && !metadataPath(p)
}

func (m *FileManager) normalizeTargetPaths(paths []string) ([]string, error) {
	var normalized []string
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			return nil, fmt.Errorf("empty path")
		}
		absolute, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(m.WS.RepoRoot, absolute)
		rel = filepath.ToSlash(rel)
		if err != nil || !safeRelative(rel) {
			return nil, fmt.Errorf("path %q is outside workspace, contains unsupported characters, or selects Git metadata", p)
		}
		if strings.Contains(rel, "**") {
			return nil, fmt.Errorf("** is not supported: %q", p)
		}
		if HasWildcard(rel) {
			if _, err := path.Match(rel, ""); err != nil {
				return nil, fmt.Errorf("invalid pattern %q: %w", p, err)
			}
		}
		if !seen[rel] {
			normalized = append(normalized, rel)
			seen[rel] = true
		}
	}
	if len(normalized) == 0 {
		return nil, fmt.Errorf("no paths specified")
	}
	return normalized, nil
}

func (m *FileManager) collectLocalFiles(paths []string) ([]FileInfo, error) {
	patterns, err := m.normalizeTargetPaths(paths)
	if err != nil {
		return nil, err
	}
	entries, err := scanLocal(m.WS.RepoRoot, false, scanRoots(patterns)...)
	if err != nil {
		return nil, err
	}
	return selectFiles(entries, patterns)
}

// selectFiles applies identical matching rules to local and remote inventories.
func selectFiles(entries []scanEntry, patterns []string) ([]FileInfo, error) {
	selected := map[string]FileInfo{}
	reported := map[string]bool{}
	for _, pattern := range patterns {
		matched := false
		for _, e := range entries {
			match := pattern == "." || e.RelPath == pattern || strings.HasPrefix(e.RelPath, pattern+"/")
			if HasWildcard(pattern) {
				candidate := e.RelPath
				if !strings.Contains(pattern, "/") {
					candidate = path.Base(candidate)
				}
				match, _ = path.Match(pattern, candidate)
			}
			if HasWildcard(pattern) && (e.Kind == "L" || e.Kind == "E") {
				scope := scanRoots([]string{pattern})[0]
				inScope := scope == "." || e.RelPath == scope || strings.HasPrefix(e.RelPath, scope+"/") || strings.HasPrefix(scope, e.RelPath+"/")
				if inScope && e.Kind == "E" {
					return nil, fmt.Errorf("cannot scan %q: %s", e.RelPath, e.Detail)
				}
				if inScope && e.Kind == "L" && !reported[e.RelPath] {
					fmt.Fprintf(os.Stderr, "Skipped symbolic link: %q (use --follow-symlinks to copy its target)\n", e.RelPath)
					reported[e.RelPath] = true
				}
			}
			// A request below a skipped directory link is a skipped selection as well.
			if e.Kind == "L" && strings.HasPrefix(pattern, e.RelPath+"/") {
				match = true
			}
			if !match {
				continue
			}
			if !safeRelative(e.RelPath) {
				return nil, fmt.Errorf("unsupported source path %q", e.RelPath)
			}
			matched = true
			switch e.Kind {
			case "L":
				if !reported[e.RelPath] {
					fmt.Fprintf(os.Stderr, "Skipped symbolic link: %q (use --follow-symlinks to copy its target)\n", e.RelPath)
					reported[e.RelPath] = true
				}
			case "E":
				return nil, fmt.Errorf("cannot scan %q: %s", e.RelPath, e.Detail)
			case "F":
				selected[e.RelPath] = FileInfo{RelPath: e.RelPath, SizeBytes: e.SizeBytes}
			}
		}
		if !matched {
			return nil, fmt.Errorf("source path or pattern %q did not match any files or directories", pattern)
		}
	}
	files := make([]FileInfo, 0, len(selected))
	for _, f := range selected {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, nil
}
