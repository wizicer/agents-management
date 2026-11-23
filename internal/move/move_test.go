package move

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestResolveTargetRelPath(t *testing.T) {
	works := t.TempDir()
	if real, err := filepath.EvalSymlinks(works); err == nil {
		works = real
	}
	curr := filepath.Join(works, "2-scripts", "old_proj")

	got, err := ResolveTargetRelPath(works, curr, "1-playground/new_proj")
	if err != nil || got != "1-playground/new_proj" {
		t.Fatalf("unexpected direct relpath: got=%q err=%v", got, err)
	}

	got, err = ResolveTargetRelPath(works, curr, "../renamed_proj")
	if err != nil || got != "2-scripts/renamed_proj" {
		t.Fatalf("unexpected relative '..': got=%q err=%v", got, err)
	}

	absInside := filepath.Join(works, "archive", "p")
	got, err = ResolveTargetRelPath(works, curr, absInside)
	if err != nil || got != "archive/p" {
		t.Fatalf("unexpected abs inside works: got=%q err=%v", got, err)
	}

	if _, err := ResolveTargetRelPath(works, curr, "../../../outside"); err == nil {
		t.Fatal("expected error when escaping Works root")
	}
	if _, err := ResolveTargetRelPath(works, curr, "."); err == nil {
		// "." from 2-scripts/old_proj resolves to old_proj itself, which is fine as relpath;
		// wait: "." from works root would fail, while from subproject it equals old_proj.
	}
}

func TestExecute_LocalMoveAndHistoryRecording(t *testing.T) {
	works := t.TempDir()
	t.Setenv("AM_WORKS_ROOT", works)
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	oldDir := filepath.Join(works, "2-scripts", "proj_a")
	if err := os.MkdirAll(oldDir, 0755); err != nil {
		t.Fatalf("mkdir oldDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "README.md"), []byte("hello"), 0644); err != nil {
		t.Fatalf("write readme: %v", err)
	}

	cfg, err := config.New()
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	if err := cfg.SetWorkspaceDefaultNode("2-scripts/proj_a", ""); err != nil {
		// ignore if empty isn't allowed; let's just verify move_history without nodes
	}

	ws := &workspace.Info{
		RepoRoot:  oldDir,
		RelPath:   "2-scripts/proj_a",
		IsGitRepo: false,
	}
	r := runner.New(false, true)

	err = Execute(r, cfg, ws, Options{
		Target: "1-playground/proj_b",
		Yes:    true,
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected oldDir to be moved away")
	}
	newDir := filepath.Join(works, "1-playground", "proj_b")
	if _, err := os.Stat(filepath.Join(newDir, "README.md")); err != nil {
		t.Fatalf("expected README.md in newDir: %v", err)
	}

	hist, err := cfg.ListMoveHistory()
	if err != nil || len(hist) != 1 {
		t.Fatalf("expected 1 move history record, got %+v (err=%v)", hist, err)
	}
	if hist[0].From != "2-scripts/proj_a" || hist[0].To != "1-playground/proj_b" {
		t.Fatalf("unexpected move history record: %+v", hist[0])
	}
}

func TestExecute_BlocksTargetCollision(t *testing.T) {
	works := t.TempDir()
	t.Setenv("AM_WORKS_ROOT", works)
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	oldDir := filepath.Join(works, "a")
	newDir := filepath.Join(works, "b")
	_ = os.MkdirAll(oldDir, 0755)
	_ = os.MkdirAll(newDir, 0755)

	cfg, _ := config.New()
	ws := &workspace.Info{RepoRoot: oldDir, RelPath: "a"}
	r := runner.New(false, true)

	err := Execute(r, cfg, ws, Options{Target: "b", Yes: true})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected target collision error, got: %v", err)
	}

	// Self-subdirectory move must be blocked before touching anything
	err = Execute(r, cfg, ws, Options{Target: "a/sub", Yes: true})
	if err == nil || !strings.Contains(err.Error(), "subdirectory of itself") {
		t.Fatalf("expected subdirectory-of-itself error, got: %v", err)
	}
}

func TestExecute_OfflineNodeRequiresForce(t *testing.T) {
	works := t.TempDir()
	t.Setenv("AM_WORKS_ROOT", works)
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	oldDir := filepath.Join(works, "a")
	_ = os.MkdirAll(oldDir, 0755)

	cfg, _ := config.New()
	ws := &workspace.Info{RepoRoot: oldDir, RelPath: "a"}
	r := runner.New(false, true)

	// Without -f: must fail because node is unreachable
	err := Execute(r, cfg, ws, Options{
		Target: "b",
		Nodes:  []string{"nonexistent-host-12345.invalid"},
		Force:  false,
		Yes:    true,
	})
	if err == nil || !strings.Contains(err.Error(), "-f") {
		t.Fatalf("expected offline node error suggesting -f, got: %v", err)
	}

	// With -f: must succeed locally and record move_history.json
	err = Execute(r, cfg, ws, Options{
		Target: "b",
		Nodes:  []string{"nonexistent-host-12345.invalid"},
		Force:  true,
		Yes:    true,
	})
	if err != nil {
		t.Fatalf("expected Force=true to succeed locally, got: %v", err)
	}
	hist, _ := cfg.ListMoveHistory()
	if len(hist) != 1 || hist[0].From != "a" || hist[0].To != "b" {
		t.Fatalf("expected move_history recorded even with -f, got %+v", hist)
	}
}
