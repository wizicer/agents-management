package archive

import (
	"os"
	"path/filepath"
	"testing"

	"agents_management/internal/config"
)

func TestMoveRepoBackupsAndHistoricalLookup(t *testing.T) {
	tmp := t.TempDir()
	archiveRoot := filepath.Join(tmp, "Backup", "git")
	t.Setenv("AM_ARCHIVE_DIR", archiveRoot)
	t.Setenv("AM_CONFIG_DIR", filepath.Join(tmp, "cfg"))

	oldDir := filepath.Join(archiveRoot, "1-old", "proj")
	if err := os.MkdirAll(oldDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "20261124-100000.bundle"), []byte("bundle"), 0644); err != nil {
		t.Fatal(err)
	}

	// Test MoveRepoBackups
	moved, err := MoveRepoBackups("1-old/proj", "2-new/proj")
	if err != nil || moved != 1 {
		t.Fatalf("expected 1 moved file, got moved=%d err=%v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(archiveRoot, "2-new", "proj", "20261124-100000.bundle")); err != nil {
		t.Fatalf("expected bundle in new dir: %v", err)
	}

	// Test findHistoricalArchives fallback when backup remained at old path
	cfg, _ := config.New()
	_ = cfg.RecordMove("1-old/legacy", "2-new/legacy")
	legacyDir := filepath.Join(archiveRoot, "1-old", "legacy")
	_ = os.MkdirAll(legacyDir, 0755)
	_ = os.WriteFile(filepath.Join(legacyDir, "20261124-110000.bundle"), []byte("legacy"), 0644)

	foundDir, versions, fromRel, err := findHistoricalArchives(cfg, archiveRoot, "2-new/legacy")
	if err != nil || len(versions) != 1 || fromRel != "1-old/legacy" || foundDir != legacyDir {
		t.Fatalf("unexpected historical lookup: dir=%q versions=%d from=%q err=%v", foundDir, len(versions), fromRel, err)
	}
}
