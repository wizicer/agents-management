package shelf

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ItemType identifies the three deliverable types and their shelf subdirectories.
type ItemType string

const (
	TypeMD   ItemType = "md"
	TypePDF  ItemType = "pdf"
	TypeSite ItemType = "site"
)

// ShelfItem records a deliverable's source mapping and content hash.
type ShelfItem struct {
	Name          string   `json:"name"`
	Type          ItemType `json:"type"`
	ShelfRelPath  string   `json:"shelf_rel_path"`
	RepoRelPath   string   `json:"repo_rel_path"`
	SourceRelPath string   `json:"source_rel_path"`
	WholeDir      bool     `json:"whole_dir,omitempty"`
	SourceHash    string   `json:"source_hash"`
	SizeBytes     int64    `json:"size_bytes,omitempty"`
	UpdatedAt     string   `json:"updated_at"`
}

// ShelfIndex represents shelf.json.
type ShelfIndex struct {
	Items []ShelfItem `json:"items"`
}

// ValidateShelfName rejects separators, control characters, and invalid filename characters.
func ValidateShelfName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("shelf item name cannot be empty")
	}
	if strings.ContainsAny(trimmed, `/\:*?"<>|`) || trimmed == "." || trimmed == ".." || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("invalid shelf name %q: directory prefixes ('/', '\\', '..') and special characters are not allowed", name)
	}
	for _, r := range trimmed {
		if r < 32 || r == 127 {
			return "", fmt.Errorf("invalid shelf name %q: control characters are not allowed", name)
		}
	}
	return trimmed, nil
}

// BuildShelfRelPath builds a normalized shelf-relative path from an item type and name.
func BuildShelfRelPath(t ItemType, name string) (string, error) {
	cleanName, err := ValidateShelfName(name)
	if err != nil {
		return "", err
	}
	switch t {
	case TypeMD:
		base := strings.TrimSuffix(cleanName, ".md")
		return "md/" + base + ".md", nil
	case TypePDF:
		base := strings.TrimSuffix(cleanName, ".pdf")
		return "pdf/" + base + ".pdf", nil
	case TypeSite:
		base := strings.TrimSuffix(cleanName, ".zip")
		return "site/" + base + ".zip", nil
	default:
		return "", fmt.Errorf("unsupported shelf type %q (expected md, pdf, or site)", t)
	}
}

// NormalizeBaseName removes an existing extension to obtain a canonical ShelfItem.Name.
func NormalizeBaseName(t ItemType, rawName string) (string, error) {
	clean, err := ValidateShelfName(rawName)
	if err != nil {
		return "", err
	}
	switch t {
	case TypeMD:
		return strings.TrimSuffix(clean, ".md"), nil
	case TypePDF:
		return strings.TrimSuffix(clean, ".pdf"), nil
	case TypeSite:
		return strings.TrimSuffix(clean, ".zip"), nil
	default:
		return clean, nil
	}
}

// DefaultShelfName derives a name from the source and repository.
func DefaultShelfName(repoRelPath, sourceRelPath string, t ItemType) string {
	base := cleanBaseWithoutExt(sourceRelPath, t)
	low := strings.ToLower(base)
	generic := low == "readme" || low == "index" || low == "dist" || low == "build" || low == "out" || low == "site" || low == "docs"
	if generic && repoRelPath != "" {
		repoBase := filepath.Base(filepath.FromSlash(repoRelPath))
		if repoBase != "" && repoBase != "." {
			return repoBase + "_" + base
		}
	}
	return base
}

// SuggestShelfNames returns distinct default, relative-path, repository-prefixed, and full-path names.
func SuggestShelfNames(repoRelPath, sourceRelPath string, t ItemType) []string {
	base := cleanBaseWithoutExt(sourceRelPath, t)
	repoBase := filepath.Base(filepath.FromSlash(repoRelPath))

	srcNoExt := filepath.ToSlash(sourceRelPath)
	if t != TypeSite || strings.HasSuffix(strings.ToLower(srcNoExt), ".html") || strings.HasSuffix(strings.ToLower(srcNoExt), ".htm") {
		srcNoExt = strings.TrimSuffix(srcNoExt, filepath.Ext(srcNoExt))
	}
	inRepoRel := strings.ReplaceAll(strings.Trim(srcNoExt, "/"), "/", "_")

	var rawCandidates []string
	rawCandidates = append(rawCandidates, DefaultShelfName(repoRelPath, sourceRelPath, t))

	if inRepoRel != "" {
		rawCandidates = append(rawCandidates, inRepoRel)
	}

	// Also suggest names without a trailing dist directory or index filename.
	if strings.EqualFold(base, "dist") || strings.EqualFold(base, "index") {
		parentInRepo := strings.Trim(filepath.ToSlash(filepath.Dir(filepath.FromSlash(sourceRelPath))), "./")
		parentInRepoUnderscore := strings.ReplaceAll(parentInRepo, "/", "_")
		if parentInRepoUnderscore != "" {
			rawCandidates = append(rawCandidates, parentInRepoUnderscore)
			if repoBase != "" && repoBase != "." {
				rawCandidates = append(rawCandidates, repoBase+"_"+parentInRepoUnderscore)
			}
			fullNoDist := strings.Trim(filepath.ToSlash(repoRelPath)+"/"+parentInRepo, "/")
			fullNoDist = strings.ReplaceAll(fullNoDist, "/", "_")
			if fullNoDist != "" {
				rawCandidates = append(rawCandidates, fullNoDist)
			}
		} else if repoBase != "" && repoBase != "." {
			rawCandidates = append(rawCandidates, repoBase)
		}
	}

	if repoBase != "" && repoBase != "." {
		rawCandidates = append(rawCandidates, repoBase+"_"+base)
		if inRepoRel != "" {
			rawCandidates = append(rawCandidates, repoBase+"_"+inRepoRel)
		}
	}

	// For full-path names, replace slashes in repository and source paths with underscores.
	fullJoined := strings.Trim(filepath.ToSlash(repoRelPath)+"/"+srcNoExt, "/")
	fullJoined = strings.ReplaceAll(fullJoined, "/", "_")
	if fullJoined != "" {
		rawCandidates = append(rawCandidates, fullJoined)
	}

	seen := make(map[string]bool)
	var out []string
	for _, c := range rawCandidates {
		if c == "" || seen[c] {
			continue
		}
		if _, err := ValidateShelfName(c); err != nil {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

func cleanBaseWithoutExt(sourceRelPath string, t ItemType) string {
	base := filepath.Base(filepath.FromSlash(sourceRelPath))
	if t != TypeSite || strings.HasSuffix(strings.ToLower(base), ".html") || strings.HasSuffix(strings.ToLower(base), ".htm") {
		ext := filepath.Ext(base)
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

func shelfIndexPath() (string, error) {
	if envDir := strings.TrimSpace(os.Getenv("AM_CONFIG_DIR")); envDir != "" {
		return filepath.Join(filepath.Clean(envDir), "shelf.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "agents-management", "shelf.json"), nil
}

// LoadIndex reads shelf.json.
func LoadIndex() (*ShelfIndex, error) {
	path, err := shelfIndexPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &ShelfIndex{}, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return &ShelfIndex{}, nil
	}
	var idx ShelfIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("corrupted shelf.json: %w", err)
	}
	return &idx, nil
}

// SaveIndex writes shelf.json.
func SaveIndex(idx *ShelfIndex) error {
	path, err := shelfIndexPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// RenameRepoRelPath updates shelf.json repository paths after am move.
func RenameRepoRelPath(oldRel, newRel string) (int, error) {
	oldKey := filepath.ToSlash(strings.TrimSpace(oldRel))
	newKey := filepath.ToSlash(strings.TrimSpace(newRel))
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return 0, nil
	}

	idx, err := LoadIndex()
	if err != nil {
		return 0, err
	}
	updated := 0
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range idx.Items {
		if idx.Items[i].RepoRelPath == oldKey {
			idx.Items[i].RepoRelPath = newKey
			idx.Items[i].UpdatedAt = now
			updated++
		}
	}
	if updated == 0 {
		return 0, nil
	}
	if err := SaveIndex(idx); err != nil {
		return 0, err
	}
	return updated, nil
}
