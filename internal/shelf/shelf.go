package shelf

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agents_management/internal/config"
	"agents_management/internal/workspace"
)

// Manager scans, adds, updates, removes, and renames shelf deliverables.
type Manager struct {
	Cfg       *config.Manager
	WS        *workspace.Info
	ShelfRoot string
}

// New creates a shelf.Manager using the shelf root from config.Manager.
func New(cfg *config.Manager, ws *workspace.Info) (*Manager, error) {
	if cfg == nil {
		var err error
		cfg, err = config.New()
		if err != nil {
			return nil, err
		}
	}
	root, err := cfg.GetShelfRoot()
	if err != nil {
		return nil, err
	}
	return &Manager{
		Cfg:       cfg,
		WS:        ws,
		ShelfRoot: root,
	}, nil
}

// ScanStatus describes a local candidate's synchronization state on the shelf.
type ScanStatus string

const (
	StatusNotShelved ScanStatus = "not_shelved"
	StatusUpToDate   ScanStatus = "up_to_date"
	StatusOutdated   ScanStatus = "outdated"
)

// ScanCandidate describes a local deliverable discovered by scan.
type ScanCandidate struct {
	SourceRelPath string     `json:"source_rel_path"`
	Type          ItemType   `json:"type"`
	SuggestedName string     `json:"suggested_name"`
	Status        ScanStatus `json:"status"`
	ShelfName     string     `json:"shelf_name,omitempty"`
	ShelfRelPath  string     `json:"shelf_rel_path,omitempty"`
}

// AddOptions configures am shelf add.
type AddOptions struct {
	Source   string
	Name     string
	WholeDir bool
	Force    bool
}

// UpdateOptions configures am shelf update.
type UpdateOptions struct {
	Name  string
	All   bool
	Force bool
}

// UpdateResult records one item's update result.
type UpdateResult struct {
	Item   ShelfItem
	Action string // "updated" | "unchanged" | "missing_source"
}

// RemoveOptions configures am shelf remove.
type RemoveOptions struct {
	Name     string
	KeepFile bool
}

// Scan discovers workspace deliverables and compares them with shelf.json.
func (m *Manager) Scan() ([]ScanCandidate, error) {
	if m.WS == nil || m.WS.RepoRoot == "" {
		return nil, fmt.Errorf("not inside a valid workspace under ~/Works/")
	}

	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	// Index shelved items by repository-relative and source-relative paths.
	existingMap := make(map[string]ShelfItem)
	for _, it := range idx.Items {
		if it.RepoRelPath == m.WS.RelPath {
			existingMap[it.SourceRelPath] = it
		}
	}

	var candidates []ScanCandidate
	seenSource := make(map[string]bool)

	err = filepath.WalkDir(m.WS.RepoRoot, func(path string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != m.WS.RepoRoot && ignoredWalkDirs[name] {
				return filepath.SkipDir
			}
			// Suggest entire site directories containing index.html while still scanning individual deliverables.
			if path != m.WS.RepoRoot {
				if entry, sErr := os.Stat(filepath.Join(path, "index.html")); sErr == nil && !entry.IsDir() {
					rel, rErr := filepath.Rel(m.WS.RepoRoot, path)
					if rErr == nil {
						relSlash := filepath.ToSlash(rel)
						if !seenSource[relSlash] {
							seenSource[relSlash] = true
							candidates = append(candidates, m.buildCandidate(relSlash, path, TypeSite, true, existingMap))
						}
					}
				}
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(name))
		var t ItemType
		switch ext {
		case ".md":
			t = TypeMD
		case ".pdf":
			t = TypePDF
		case ".html", ".htm":
			t = TypeSite
		default:
			return nil
		}

		rel, rErr := filepath.Rel(m.WS.RepoRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if seenSource[relSlash] {
			return nil
		}
		seenSource[relSlash] = true
		candidates = append(candidates, m.buildCandidate(relSlash, path, t, false, existingMap))
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Type != candidates[j].Type {
			return candidates[i].Type < candidates[j].Type
		}
		return candidates[i].SourceRelPath < candidates[j].SourceRelPath
	})
	return candidates, nil
}

func (m *Manager) buildCandidate(sourceRel, sourceAbs string, t ItemType, wholeDir bool, existingMap map[string]ShelfItem) ScanCandidate {
	cand := ScanCandidate{
		SourceRelPath: sourceRel,
		Type:          t,
		SuggestedName: DefaultShelfName(m.WS.RelPath, sourceRel, t),
		Status:        StatusNotShelved,
	}

	if item, ok := existingMap[sourceRel]; ok {
		cand.ShelfName = item.Name
		cand.ShelfRelPath = item.ShelfRelPath
		cand.Status = StatusUpToDate
		baseDir, files, err := CollectSourceFiles(sourceAbs, m.WS.RepoRoot, item.Type, item.WholeDir)
		if err == nil {
			if currHash, hErr := ComputeSourceHash(baseDir, files); hErr == nil && currHash != item.SourceHash {
				cand.Status = StatusOutdated
			}
		} else {
			cand.Status = StatusOutdated
		}
	}
	return cand
}

// Add packages or copies a local deliverable to ShelfRoot and records its mapping.
func (m *Manager) Add(opts AddOptions) (*ShelfItem, error) {
	if m.WS == nil || m.WS.RepoRoot == "" {
		return nil, fmt.Errorf("not inside a valid workspace under ~/Works/")
	}
	rawSrc := strings.TrimSpace(opts.Source)
	if rawSrc == "" {
		return nil, fmt.Errorf("source path is required")
	}

	var sourceAbs string
	if filepath.IsAbs(rawSrc) {
		sourceAbs = filepath.Clean(rawSrc)
	} else {
		sourceAbs = filepath.Clean(filepath.Join(m.WS.RepoRoot, filepath.FromSlash(rawSrc)))
	}

	relToRepo, err := filepath.Rel(m.WS.RepoRoot, sourceAbs)
	if err != nil || strings.HasPrefix(relToRepo, "..") {
		return nil, fmt.Errorf("source %q must be inside workspace %q", rawSrc, m.WS.RepoRoot)
	}
	sourceRel := filepath.ToSlash(relToRepo)

	t, err := DetectSourceType(sourceAbs)
	if err != nil {
		return nil, err
	}

	rawName := strings.TrimSpace(opts.Name)
	if rawName == "" {
		rawName = DefaultShelfName(m.WS.RelPath, sourceRel, t)
	}
	normName, err := NormalizeBaseName(t, rawName)
	if err != nil {
		return nil, err
	}
	shelfRel, err := BuildShelfRelPath(t, normName)
	if err != nil {
		return nil, err
	}

	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	existingIdx := -1
	for i, it := range idx.Items {
		if it.RepoRelPath == m.WS.RelPath && it.SourceRelPath == sourceRel {
			if !opts.Force {
				return nil, fmt.Errorf("source %q is already shelved as %q (use 'update'/'rename' or -f to replace)", sourceRel, it.ShelfRelPath)
			}
			// When forcing the same source under a new name, remove its old item and file first.
			if it.ShelfRelPath != shelfRel {
				oldAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(it.ShelfRelPath))
				_ = os.Remove(oldAbs)
			}
			existingIdx = i
			break
		}
	}
	if existingIdx == -1 {
		for i, it := range idx.Items {
			if it.ShelfRelPath == shelfRel {
				existingIdx = i
				break
			}
		}
	}

	dstAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(shelfRel))
	if !opts.Force {
		if existingIdx != -1 {
			return nil, fmt.Errorf("shelf target %q already exists in shelf.json (use --name <other> or -f to overwrite)", shelfRel)
		}
		if _, sErr := os.Stat(dstAbs); sErr == nil {
			return nil, fmt.Errorf("target file already exists at %s (use --name <other> or -f to overwrite)", dstAbs)
		}
	}

	baseDir, files, err := CollectSourceFiles(sourceAbs, m.WS.RepoRoot, t, opts.WholeDir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no packable files found in %s", sourceAbs)
	}

	hash, err := ComputeSourceHash(baseDir, files)
	if err != nil {
		return nil, err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	item := ShelfItem{
		Name:          normName,
		Type:          t,
		ShelfRelPath:  shelfRel,
		RepoRelPath:   m.WS.RelPath,
		SourceRelPath: sourceRel,
		WholeDir:      opts.WholeDir,
		SourceHash:    hash,
		UpdatedAt:     nowStr,
	}

	var sizeBytes int64
	if t == TypeSite {
		meta := BuildSiteMeta(baseDir, files, item)
		sizeBytes, err = PackSiteZip(baseDir, files, dstAbs, &meta)
	} else {
		sizeBytes, err = CopyDeliverable(sourceAbs, dstAbs)
	}
	if err != nil {
		return nil, err
	}
	item.SizeBytes = sizeBytes

	if existingIdx != -1 {
		idx.Items[existingIdx] = item
	} else {
		idx.Items = append(idx.Items, item)
	}
	if err := SaveIndex(idx); err != nil {
		return nil, err
	}
	return &item, nil
}

// Update recopies or repackages changed sources unless Force requests an unconditional update.
func (m *Manager) Update(opts UpdateOptions) ([]UpdateResult, error) {
	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	worksRoot, err := workspace.GetWorksRoot()
	if err != nil {
		return nil, err
	}
	if realWorks, rErr := filepath.EvalSymlinks(worksRoot); rErr == nil {
		worksRoot = realWorks
	}

	targetName := strings.TrimSpace(opts.Name)
	var results []UpdateResult
	changed := false

	for i := range idx.Items {
		it := idx.Items[i]
		if targetName != "" {
			if it.Name != targetName && it.ShelfRelPath != targetName {
				continue
			}
		} else if !opts.All {
			if m.WS == nil || it.RepoRelPath != m.WS.RelPath {
				continue
			}
		}

		repoAbs := filepath.Join(worksRoot, filepath.FromSlash(it.RepoRelPath))
		sourceAbs := filepath.Join(repoAbs, filepath.FromSlash(it.SourceRelPath))
		if _, sErr := os.Stat(sourceAbs); sErr != nil {
			results = append(results, UpdateResult{Item: it, Action: "missing_source"})
			continue
		}

		baseDir, files, cErr := CollectSourceFiles(sourceAbs, repoAbs, it.Type, it.WholeDir)
		if cErr != nil {
			return results, fmt.Errorf("failed to collect source for %s: %w", it.Name, cErr)
		}
		newHash, hErr := ComputeSourceHash(baseDir, files)
		if hErr != nil {
			return results, fmt.Errorf("failed to hash %s: %w", it.Name, hErr)
		}

		dstAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(it.ShelfRelPath))
		_, dstErr := os.Stat(dstAbs)
		if !opts.Force && newHash == it.SourceHash && dstErr == nil {
			results = append(results, UpdateResult{Item: it, Action: "unchanged"})
			continue
		}

		nowStr := time.Now().UTC().Format(time.RFC3339)
		updatedItem := idx.Items[i]
		updatedItem.SourceHash = newHash
		updatedItem.UpdatedAt = nowStr

		var sizeBytes int64
		var pErr error
		if it.Type == TypeSite {
			meta := BuildSiteMeta(baseDir, files, updatedItem)
			sizeBytes, pErr = PackSiteZip(baseDir, files, dstAbs, &meta)
		} else {
			sizeBytes, pErr = CopyDeliverable(sourceAbs, dstAbs)
		}
		if pErr != nil {
			return results, fmt.Errorf("failed to update %s: %w", it.Name, pErr)
		}

		updatedItem.SizeBytes = sizeBytes
		idx.Items[i] = updatedItem
		changed = true
		results = append(results, UpdateResult{Item: idx.Items[i], Action: "updated"})
	}

	if targetName != "" && len(results) == 0 {
		return nil, fmt.Errorf("shelf item %q not found", targetName)
	}

	if changed {
		if err := SaveIndex(idx); err != nil {
			return results, err
		}
	}
	return results, nil
}

// Remove unregisters a shelf item and deletes its deliverable file.
func (m *Manager) Remove(opts RemoveOptions) (*ShelfItem, error) {
	target := strings.TrimSpace(opts.Name)
	if target == "" {
		return nil, fmt.Errorf("item name is required")
	}

	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	matchIdx, err := findUniqueItemIndex(idx.Items, target)
	if err != nil {
		return nil, err
	}

	removed := idx.Items[matchIdx]
	if !opts.KeepFile {
		dstAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(removed.ShelfRelPath))
		if err := os.Remove(dstAbs); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to remove shelf file %s: %w", dstAbs, err)
		}
	}

	idx.Items = append(idx.Items[:matchIdx], idx.Items[matchIdx+1:]...)
	if err := SaveIndex(idx); err != nil {
		return nil, err
	}
	return &removed, nil
}

// Rename changes only the shelf item and destination filename, leaving the source untouched.
func (m *Manager) Rename(oldName, newName string) (*ShelfItem, error) {
	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	matchIdx, err := findUniqueItemIndex(idx.Items, strings.TrimSpace(oldName))
	if err != nil {
		return nil, err
	}

	item := idx.Items[matchIdx]
	cleanNew, err := NormalizeBaseName(item.Type, newName)
	if err != nil {
		return nil, err
	}
	newShelfRel, err := BuildShelfRelPath(item.Type, cleanNew)
	if err != nil {
		return nil, err
	}
	if newShelfRel == item.ShelfRelPath {
		return nil, fmt.Errorf("new name %q resolves to the same shelf path %q", newName, newShelfRel)
	}

	for i, other := range idx.Items {
		if i != matchIdx && other.ShelfRelPath == newShelfRel {
			return nil, fmt.Errorf("target shelf path %q already exists", newShelfRel)
		}
	}

	oldAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(item.ShelfRelPath))
	newAbs := filepath.Join(m.ShelfRoot, filepath.FromSlash(newShelfRel))

	caseOnly := strings.EqualFold(oldAbs, newAbs)
	if !caseOnly {
		if _, err := os.Stat(newAbs); err == nil {
			return nil, fmt.Errorf("target file already exists at %s", newAbs)
		}
	}

	if err := os.MkdirAll(filepath.Dir(newAbs), 0755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(oldAbs); err == nil {
		if caseOnly {
			tmp := fmt.Sprintf("%s.__am_tmp_%d", oldAbs, time.Now().UnixNano())
			if err := os.Rename(oldAbs, tmp); err != nil {
				return nil, err
			}
			if err := os.Rename(tmp, newAbs); err != nil {
				_ = os.Rename(tmp, oldAbs)
				return nil, err
			}
		} else if err := os.Rename(oldAbs, newAbs); err != nil {
			return nil, err
		}
	}

	idx.Items[matchIdx].Name = cleanNew
	idx.Items[matchIdx].ShelfRelPath = newShelfRel
	idx.Items[matchIdx].UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	if err := SaveIndex(idx); err != nil {
		return nil, err
	}
	return &idx.Items[matchIdx], nil
}

// List returns the current workspace's items unless allRepos requests all workspaces.
func (m *Manager) List(allRepos bool) ([]ShelfItem, error) {
	idx, err := LoadIndex()
	if err != nil {
		return nil, err
	}

	var out []ShelfItem
	for _, it := range idx.Items {
		if !allRepos && m.WS != nil && m.WS.RelPath != "" && it.RepoRelPath != m.WS.RelPath {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func findUniqueItemIndex(items []ShelfItem, query string) (int, error) {
	var exact []int
	for i, it := range items {
		if it.ShelfRelPath == query || it.Name == query {
			exact = append(exact, i)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		var paths []string
		for _, idx := range exact {
			paths = append(paths, items[idx].ShelfRelPath)
		}
		return -1, fmt.Errorf("ambiguous shelf item name %q (matches %s); specify full shelf path like %q", query, strings.Join(paths, ", "), paths[0])
	}
	return -1, fmt.Errorf("shelf item %q not found", query)
}
