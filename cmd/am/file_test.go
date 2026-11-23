package main

import (
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"os"
	"path/filepath"
	"testing"
)

func TestParseFileTransferArgs(t *testing.T) {
	opts, err := parseFileTransferArgs([]string{"pull", "*.zip", "key=value.csv", "--node", "node-a", "--follow-symlinks", "--max-size=10M", "--proto=tar"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Node != "node-a" || len(opts.Paths) != 2 || opts.Paths[0] != "*.zip" || opts.Paths[1] != "key=value.csv" || !opts.FollowSymlinks || opts.MaxSize != "10M" || opts.Proto != "tar" {
		t.Fatalf("unexpected options: %+v", opts)
	}
	opts, err = parseFileTransferArgs([]string{"push", "--", "-h"})
	if err != nil || opts == nil || opts.Paths[0] != "-h" {
		t.Fatalf("literal arguments: %+v %v", opts, err)
	}
	for _, args := range [][]string{{"push"}, {"pull", "--node"}, {"push", "a", "--unknown"}, {"push", "a", "--proto="}, {"push", "a", "--dry-run=true"}, {"invalid", "a"}} {
		if _, err := parseFileTransferArgs(args); err == nil {
			t.Fatalf("accepted invalid arguments %v", args)
		}
	}
}

func TestFileAndGitShareNodeBindings(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AM_WORKS_ROOT", root)
	project := filepath.Join(root, "project")
	if err := os.Mkdir(project, 0755); err != nil {
		t.Fatal(err)
	}
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(project); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(previous)
	cfg, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddNode("test-node"); err != nil {
		t.Fatal(err)
	}
	r := runner.New(false, true)
	handleFileNode(r, cfg, []string{"default", "test-node"})
	def, err := cfg.GetWorkspaceDefaultNode("project")
	if err != nil || def != "test-node" {
		t.Fatalf("file default: %s %v", def, err)
	}
	handleGitNode(r, cfg, []string{"remove", "test-node"}, false)
	def, err = cfg.GetWorkspaceDefaultNode("project")
	nodes, nodeErr := cfg.GetWorkspaceNodes("project")
	if err != nil || nodeErr != nil || def != "" || len(nodes) != 0 {
		t.Fatalf("shared removal: %s %v %v %v", def, nodes, err, nodeErr)
	}
}
