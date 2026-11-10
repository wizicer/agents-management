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

	addSession(records, "Antigravity", "1", "Test Title", []string{"/tmp/a/"})
	addSession(records, "Antigravity", "1", "Alternative Title", []string{"file:///tmp/a", "/tmp/b"})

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
}
