package config

import (
	"testing"
)

func TestMoveHistoryChainAndAncestors(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	mgr, err := New()
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if err := mgr.RecordMove("1-a/proj", "2-b/proj"); err != nil {
		t.Fatalf("RecordMove 1 failed: %v", err)
	}
	if err := mgr.RecordMove("2-b/proj", "3-c/proj_renamed"); err != nil {
		t.Fatalf("RecordMove 2 failed: %v", err)
	}

	target, chain, found, err := mgr.ResolveMovedTarget("1-a/proj")
	if err != nil || !found {
		t.Fatalf("ResolveMovedTarget failed: found=%v err=%v", found, err)
	}
	if target != "3-c/proj_renamed" || len(chain) != 2 {
		t.Fatalf("unexpected resolution: target=%q chain=%+v", target, chain)
	}

	ancestors, err := mgr.FindHistoricalPathsFor("3-c/proj_renamed")
	if err != nil {
		t.Fatalf("FindHistoricalPathsFor failed: %v", err)
	}
	if len(ancestors) != 2 {
		t.Fatalf("expected 2 ancestors, got %+v", ancestors)
	}
	// Most recent hop first
	if ancestors[0].From != "2-b/proj" || ancestors[1].From != "1-a/proj" {
		t.Fatalf("unexpected ancestor order: %+v", ancestors)
	}
}

func TestRenameWorkspaceSettings(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	mgr, err := New()
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if err := mgr.SetWorkspaceDefaultNode("old/proj", "macmini"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode failed: %v", err)
	}

	if err := mgr.RenameWorkspaceSettings("old/proj", "new/proj"); err != nil {
		t.Fatalf("RenameWorkspaceSettings failed: %v", err)
	}

	oldCfg, err := mgr.GetWorkspaceSettings("old/proj")
	if err != nil {
		t.Fatalf("GetWorkspaceSettings old failed: %v", err)
	}
	if oldCfg != nil && (oldCfg.DefaultNode != "" || len(oldCfg.Nodes) > 0) {
		t.Fatalf("expected old/proj settings to be removed, got %+v", oldCfg)
	}

	newCfg, err := mgr.GetWorkspaceSettings("new/proj")
	if err != nil || newCfg == nil {
		t.Fatalf("GetWorkspaceSettings new failed: cfg=%+v err=%v", newCfg, err)
	}
	if newCfg.DefaultNode != "macmini" {
		t.Fatalf("expected DefaultNode macmini, got %q", newCfg.DefaultNode)
	}
}
