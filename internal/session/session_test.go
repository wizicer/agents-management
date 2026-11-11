package session

import (
	"testing"
)

func TestNormalizeDir(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"file:///Users/testuser/Works/repo", "/Users/testuser/Works/repo"},
		{"file:///Users/testuser/Works/repo/", "/Users/testuser/Works/repo"},
		{"/Users/testuser/Works/repo/", "/Users/testuser/Works/repo"},
		{"/Users/testuser/Works/repo", "/Users/testuser/Works/repo"},
		{"/", "/"},
	}

	for _, c := range cases {
		got := normalizeDir(c.input)
		if got != c.expected {
			t.Errorf("normalizeDir(%q) = %q, expected %q", c.input, got, c.expected)
		}
	}
}

func TestAddSessionDeduplication(t *testing.T) {
	records := make(map[string]*RawSession)

	addSession(records, "Antigravity", "1", "Test Title", []string{"/tmp/a/"}, 1000)
	addSession(records, "Antigravity", "1", "Alternative Title", []string{"file:///tmp/a", "/tmp/b"}, 2000)

	if len(records) != 1 {
		t.Fatalf("expected 1 session record, got %d", len(records))
	}

	sess := records["Antigravity:1"]
	if sess.Title != "Test Title" {
		t.Errorf("expected initial title to be preserved, got %q", sess.Title)
	}
	if len(sess.Directories) != 2 {
		t.Errorf("expected 2 unique directories, got %d (%+v)", len(sess.Directories), sess.Directories)
	}
	if sess.UpdatedAt != 2000 {
		t.Errorf("expected UpdatedAt 2000, got %d", sess.UpdatedAt)
	}
}

func TestSortDisplaySessions(t *testing.T) {
	// 验证不同 Agent 混合排序，严格按照 UpdatedAt 逆序排列
	sessions := []*DisplaySession{
		{Product: "Antigravity", Title: "Old Antigravity Task", UpdatedAt: 1000},
		{Product: "Devin", Title: "Latest Devin Work", UpdatedAt: 5000},
		{Product: "Codex", Title: "Middle Codex Chat", UpdatedAt: 3000},
		{Product: "Antigravity", Title: "Undated Task A", UpdatedAt: 0},
		{Product: "Codex", Title: "Undated Task B", UpdatedAt: 0},
	}

	sortDisplaySessions(sessions)

	// 预期顺序：Devin (5000) -> Codex (3000) -> Antigravity (1000) -> Undated Task A -> Undated Task B
	expectedProducts := []string{"Devin", "Codex", "Antigravity", "Antigravity", "Codex"}
	for i, s := range sessions {
		if s.Product != expectedProducts[i] {
			t.Errorf("at index %d: expected product %q, got %q (title: %q, time: %d)",
				i, expectedProducts[i], s.Product, s.Title, s.UpdatedAt)
		}
	}
}

func TestParseTimeStr(t *testing.T) {
	cases := []struct {
		input       string
		shouldValid bool
	}{
		{"2026-07-25 06:59:39.459978+00:00", true},
		{"2026-06-23T22:06:37.601887Z", true},
		{"2026-07-25 06:59:39", true},
		{"", false},
		{"invalid", false},
	}

	for _, c := range cases {
		val := parseTimeStr(c.input)
		if c.shouldValid && val == 0 {
			t.Errorf("expected valid timestamp for %q, got 0", c.input)
		}
		if !c.shouldValid && val != 0 {
			t.Errorf("expected 0 for %q, got %d", c.input, val)
		}
	}
}
