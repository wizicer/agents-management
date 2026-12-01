package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agents_management/internal/runner"
	"agents_management/internal/ui"
	"agents_management/internal/workspace"
)

func TestHighlightKeyword(t *testing.T) {
	ui.SetColorEnabled(true)
	defer ui.SetColorEnabled(false)

	text := "Found an atomic Commit in git"
	kw := "commit"
	highlighted := highlightKeyword(text, kw)

	if !strings.Contains(highlighted, "Commit") {
		t.Fatalf("expected preserved casing 'Commit', got: %s", highlighted)
	}

	ui.SetColorEnabled(false)
	noColor := highlightKeyword(text, kw)
	if noColor != text {
		t.Fatalf("expected untouched text when color disabled, got: %s", noColor)
	}
}

func TestExtractSnippet(t *testing.T) {
	line := `{"content": "This is a test message regarding safe synchronization and atomic commits across machines in the distributed cluster and network nodes"}`
	idx := strings.Index(line, "atomic commits")
	snippet := extractSnippet(line, idx, len("atomic commits"), 20)

	if !strings.Contains(snippet, "atomic commits") {
		t.Fatalf("snippet did not contain keyword: %s", snippet)
	}
	if !strings.HasPrefix(snippet, "...") {
		t.Fatalf("expected prefix '...', got: %s", snippet)
	}
	if !strings.HasSuffix(snippet, "...") {
		t.Fatalf("expected suffix '...', got: %s", snippet)
	}
}

func TestFormatSessionTime(t *testing.T) {
	now := time.Now().UnixMilli()

	justNow := formatSessionTime(now - 10*1000)
	if !strings.Contains(justNow, "just now") {
		t.Fatalf("expected 'just now', got %s", justNow)
	}

	minsAgo := formatSessionTime(now - 5*60*1000)
	if !strings.Contains(minsAgo, "5 mins ago") {
		t.Fatalf("expected '5 mins ago', got %s", minsAgo)
	}

	empty := formatSessionTime(0)
	if empty != "" {
		t.Fatalf("expected empty string for 0, got %s", empty)
	}
}

func TestCompactPath(t *testing.T) {
	home := "/Users/testuser"
	path := "/Users/testuser/Works/project"
	compact := compactPath(path, home)
	if compact != "~/Works/project" {
		t.Fatalf("expected ~/Works/project, got %s", compact)
	}

	other := "/var/log/syslog"
	if compactPath(other, home) != other {
		t.Fatalf("expected unchanged path for outside home, got %s", compactPath(other, home))
	}
}

func TestGrepFile(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "transcript.jsonl")

	content := `{"role": "user", "content": "Please implement safe sync with remote node"}
{"role": "assistant", "content": "Checking sync status and divergence"}
{"role": "tool", "content": "Git commit created with hash 123456"}
`
	if err := os.WriteFile(testFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	matches, total := grepFile(testFile, "sync", "sync", false, 5, 20)
	if total != 2 {
		t.Fatalf("expected 2 matches for 'sync', got %d", total)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 snippet matches, got %d", len(matches))
	}
	if matches[0].LineNum != 1 {
		t.Fatalf("expected match on line 1, got %d", matches[0].LineNum)
	}
	if matches[1].LineNum != 2 {
		t.Fatalf("expected match on line 2, got %d", matches[1].LineNum)
	}

	// Test case-sensitive matching.
	matchesCase, totalCase := grepFile(testFile, "Git", "git", true, 5, 20)
	if totalCase != 1 {
		t.Fatalf("expected 1 match for 'Git' case-sensitive, got %d", totalCase)
	}
	if len(matchesCase) != 1 || matchesCase[0].LineNum != 3 {
		t.Fatalf("expected match on line 3, got %v", matchesCase)
	}
}

func TestGrepEmptyKeyword(t *testing.T) {
	r := runner.New(false, false)
	ws := &workspace.Info{RepoRoot: "/tmp"}
	mgr := New(r, ws)

	err := mgr.Grep(GrepOptions{Keyword: "   "})
	if err == nil {
		t.Fatalf("expected error for empty keyword, got nil")
	}
}
