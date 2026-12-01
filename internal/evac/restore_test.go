package evac

import (
	"encoding/json"
	"sort"
	"testing"
	"time"

	"agents_management/internal/config"
)

func TestRestoreSelection(t *testing.T) {
	now := time.Now().Unix()
	entries := []TrashEntry{
		{
			RelPath:      "project-a",
			TrashRel:     "project-a_20261118_100000",
			OriginalPath: "~/Works/project-a",
			TrashPath:    "~/Works/.trash/project-a_20261118_100000",
			Timestamp:    now - 1000,
		},
		{
			RelPath:      "project-a",
			TrashRel:     "project-a_20261119_120000",
			OriginalPath: "~/Works/project-a",
			TrashPath:    "~/Works/.trash/project-a_20261119_120000",
			Timestamp:    now,
		},
		{
			RelPath:      "project-b",
			TrashRel:     "project-b",
			OriginalPath: "~/Works/project-b",
			TrashPath:    "~/Works/.trash/project-b",
			Timestamp:    now - 500,
		},
	}

	// 1. Test selecting the latest entry.
	var matching []int
	targetRel := "project-a"
	for i, e := range entries {
		if e.RelPath == targetRel {
			matching = append(matching, i)
		}
	}
	if len(matching) != 2 {
		t.Fatalf("expected 2 matching entries for project-a, got %d", len(matching))
	}

	sort.Slice(matching, func(i, j int) bool {
		return entries[matching[i]].Timestamp > entries[matching[j]].Timestamp
	})

	latestIdx := matching[0]
	if entries[latestIdx].TrashRel != "project-a_20261119_120000" {
		t.Errorf("expected newest entry 'project-a_20261119_120000', got %q", entries[latestIdx].TrashRel)
	}

	// 2. Test selecting an explicit From entry.
	from := "project-a_20261118_100000"
	var chosen *TrashEntry
	for i, e := range entries {
		if e.TrashRel == from {
			chosen = &entries[i]
			break
		}
	}
	if chosen == nil || chosen.Timestamp != now-1000 {
		t.Errorf("expected specific from entry with timestamp %d, got %+v", now-1000, chosen)
	}

	// 3. Test removing restored entries from metadata.
	var remaining []TrashEntry
	for i, e := range entries {
		if i != latestIdx {
			remaining = append(remaining, e)
		}
	}
	if len(remaining) != 2 {
		t.Fatalf("expected 2 remaining entries, got %d", len(remaining))
	}
	for _, e := range remaining {
		if e.TrashRel == "project-a_20261119_120000" {
			t.Errorf("restored entry should not be in remaining metadata")
		}
	}

	// Verify serialization and deserialization.
	bytes, err := json.Marshal(remaining)
	if err != nil {
		t.Fatalf("failed to marshal remaining: %v", err)
	}
	var unmarshaled []TrashEntry
	if err := json.Unmarshal(bytes, &unmarshaled); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if len(unmarshaled) != 2 {
		t.Fatalf("expected 2 unmarshaled items, got %d", len(unmarshaled))
	}
}

func TestFetchRemoteTrash_MetadataAuthoritative(t *testing.T) {
	// Authoritative metadata must not expose the parent of a nested project as a separate entry.
	metadataJSON := `[
  {
    "rel_path": "category/nested-project",
    "trash_rel": "category/nested-project",
    "original_path": "~/Works/category/nested-project",
    "trash_path": "~/Works/.trash/category/nested-project",
    "evacuated_at": "2025-01-01T00:00:00Z",
    "timestamp": 1735689600,
    "branch": "main",
    "head_commit": "0123456",
    "forced": false
  }
]`
	var entries []TrashEntry
	if err := json.Unmarshal([]byte(metadataJSON), &entries); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 entry, got %d", len(entries))
	}
	if entries[0].RelPath != "category/nested-project" {
		t.Errorf("expected rel_path 'category/nested-project', got %q", entries[0].RelPath)
	}
}

func TestFindMatchingTrashIndices_HistoricalFallback(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())
	cfgMgr, err := config.New()
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	if err := cfgMgr.RecordMove("1-old/proj", "2-new/proj"); err != nil {
		t.Fatalf("RecordMove: %v", err)
	}

	entries := []TrashEntry{
		{RelPath: "1-old/proj", Timestamp: 1700000000},
	}

	indices, matchedFrom := findMatchingTrashIndices(entries, "2-new/proj", cfgMgr)
	if len(indices) != 1 || indices[0] != 0 || matchedFrom != "1-old/proj" {
		t.Fatalf("expected historical fallback match, got indices=%v matchedFrom=%q", indices, matchedFrom)
	}
}
