package syncer

import (
	"testing"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestSyncerInit(t *testing.T) {
	r := runner.New(false, true)
	ws := &workspace.Info{
		RepoRoot: "/tmp/test",
		RelPath:  "ops/test",
		Branch:   "main",
	}
	s := New(r, ws)
	if s.WS.RelPath != "ops/test" {
		t.Fatalf("expected RelPath ops/test, got %s", s.WS.RelPath)
	}
	if s.WS.Branch != "main" {
		t.Fatalf("expected Branch main, got %s", s.WS.Branch)
	}
}

func TestPullOptions(t *testing.T) {
	opts := PullOptions{
		Branch: "feature-1",
		Rebase: true,
	}
	if opts.Branch != "feature-1" || !opts.Rebase {
		t.Fatalf("unexpected PullOptions values: %+v", opts)
	}
}
