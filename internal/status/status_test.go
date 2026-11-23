package status

import (
	"strings"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/evac"
)

func TestMatchTrashEntryAndEvacuatedDiffBadge(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())
	cfg, err := config.New()
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	_ = cfg.RecordMove("1-old/proj", "2-new/proj")

	entries := []evac.TrashEntry{
		{RelPath: "1-old/proj", TrashPath: "~/Works/.trash/1-old/proj", Timestamp: 100},
		{RelPath: "1-old/proj", TrashPath: "~/Works/.trash/1-old/proj_2", Timestamp: 200},
	}

	got := matchTrashEntry(entries, "2-new/proj", cfg)
	if got == nil || got.TrashPath != "~/Works/.trash/1-old/proj_2" {
		t.Fatalf("expected latest historical trash entry, got %+v", got)
	}

	rep := NodeStatusReport{
		Online:          true,
		WorkspaceExists: false,
		Evacuated:       got,
	}
	diffs := rep.CollectDifferences()
	if len(diffs) != 1 || !strings.Contains(diffs[0], "Evacuated (in .trash)") {
		t.Fatalf("expected Evacuated badge, got %v", diffs)
	}
}
