package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/workspace"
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
	// Verify mixed-agent sessions sort strictly by descending UpdatedAt.
	sessions := []*DisplaySession{
		{Product: "Antigravity", Title: "Old Antigravity Task", UpdatedAt: 1000},
		{Product: "Devin", Title: "Latest Devin Work", UpdatedAt: 5000},
		{Product: "Codex", Title: "Middle Codex Chat", UpdatedAt: 3000},
		{Product: "Antigravity", Title: "Undated Task A", UpdatedAt: 0},
		{Product: "Codex", Title: "Undated Task B", UpdatedAt: 0},
	}

	sortDisplaySessions(sessions)

	// Expected order: Devin, Codex, Antigravity, then the two undated tasks by title.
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

func TestExpandHistoricalDirs_FirstCommitHashOnlyLinksMissingDir(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	worksRoot := filepath.Join(tmpHome, "Works")
	newRepo := filepath.Join(worksRoot, "2-scripts", "new-repo")
	existingOldRepo := filepath.Join(worksRoot, "2-scripts", "existing-old")
	missingOldRel := "2-scripts/missing-old"

	if err := os.MkdirAll(newRepo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(existingOldRepo, 0755); err != nil {
		t.Fatal(err)
	}

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = newRepo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit("init")
	if err := os.WriteFile(filepath.Join(newRepo, "README.md"), []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	firstHash := workspace.DetectFirstCommitHash(newRepo)
	if firstHash == "" {
		t.Fatal("expected non-empty first commit hash")
	}

	cfg, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.SetWorkspaceFirstCommitHash("2-scripts/new-repo", firstHash)
	_ = cfg.SetWorkspaceFirstCommitHash("2-scripts/existing-old", firstHash)
	_ = cfg.SetWorkspaceFirstCommitHash(missingOldRel, firstHash)

	dirs := ExpandHistoricalDirs(newRepo)
	hasMissing := false
	hasExisting := false
	missingAbs := normalizeDir(filepath.Join(worksRoot, filepath.FromSlash(missingOldRel)))
	existingAbs := normalizeDir(existingOldRepo)
	for _, d := range dirs {
		if d == missingAbs {
			hasMissing = true
		}
		if d == existingAbs {
			hasExisting = true
		}
	}
	if !hasMissing {
		t.Errorf("expected missing old repo %q to be linked, got %v", missingAbs, dirs)
	}
	if hasExisting {
		t.Errorf("expected existing old repo %q NOT to be linked, got %v", existingAbs, dirs)
	}
}
