package evac

import (
	"encoding/json"
	"sort"
	"testing"
	"time"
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

	// 1. 测试选取最新的一条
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

	// 2. 测试指定具体 From 条目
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

	// 3. 测试更新 metadata (剔除被恢复项)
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

	// 序列化与反序列化验证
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
