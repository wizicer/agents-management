package session

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agents_management/internal/config"
	"agents_management/internal/workspace"
)

// ExpandHistoricalDirs adds previous workspace locations from move_history.json.
func ExpandHistoricalDirs(targetDir string) []string {
	cleaned := normalizeDir(targetDir)
	if cleaned == "" {
		return nil
	}
	dirs := []string{cleaned}
	seen := map[string]bool{cleaned: true}

	home, err := os.UserHomeDir()
	if err != nil {
		return dirs
	}
	worksRoot := filepath.Join(home, "Works")
	rel, err := filepath.Rel(worksRoot, cleaned)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return dirs
	}
	rel = filepath.ToSlash(rel)

	cfg, err := config.New()
	if err != nil {
		return dirs
	}
	records, err := cfg.FindHistoricalPathsFor(rel)
	if err != nil {
		return dirs
	}
	for _, r := range records {
		histAbs := normalizeDir(filepath.Join(worksRoot, filepath.FromSlash(r.From)))
		if histAbs != "" && !seen[histAbs] {
			seen[histAbs] = true
			dirs = append(dirs, histAbs)
		}
	}
	if firstHash := workspace.DetectFirstCommitHash(cleaned); firstHash != "" {
		if matches, mErr := cfg.FindWorkspacesByFirstCommitHash(firstHash, rel); mErr == nil {
			for _, oldRel := range matches {
				oldAbs := normalizeDir(filepath.Join(worksRoot, filepath.FromSlash(oldRel)))
				if oldAbs == "" || seen[oldAbs] {
					continue
				}
				// Link historical sessions only when the old directory no longer exists locally.
				if _, statErr := os.Stat(oldAbs); os.IsNotExist(statErr) {
					seen[oldAbs] = true
					dirs = append(dirs, oldAbs)
				}
			}
		}
	}
	return dirs
}

// FindSessionByID finds a session by ID across local agent products.
func FindSessionByID(id string) (*RawSession, error) {
	report, err := collectNativeSessions()
	if err != nil {
		return nil, err
	}
	for i := range report.Sessions {
		if report.Sessions[i].ID == id {
			return &report.Sessions[i], nil
		}
	}
	return nil, nil
}

// BuildResumeArgs resolves the executable and arguments to resume an agent session.
func BuildResumeArgs(product, sessionID, workDir string) (string, []string, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return "", nil, fmt.Errorf("session ID cannot be empty")
	}

	switch strings.ToLower(strings.TrimSpace(product)) {
	case "codex":
		bin, err := exec.LookPath("codex")
		if err != nil {
			return "", nil, fmt.Errorf("codex binary not found in PATH: %w", err)
		}
		if strings.TrimSpace(workDir) != "" {
			return bin, []string{"codex", "-C", workDir, "resume", id}, nil
		}
		return bin, []string{"codex", "resume", id}, nil
	case "antigravity", "agy":
		bin, err := exec.LookPath("agy")
		if err != nil {
			return "", nil, fmt.Errorf("agy binary not found in PATH: %w", err)
		}
		return bin, []string{"agy", "--conversation", id}, nil
	case "devin":
		bin, err := exec.LookPath("devin")
		if err != nil {
			return "", nil, fmt.Errorf("devin binary not found in PATH: %w", err)
		}
		return bin, []string{"devin", "--resume", filepath.Base(id)}, nil
	default:
		return "", nil, fmt.Errorf("unsupported agent product %q for resume", product)
	}
}
