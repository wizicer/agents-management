package archive

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func initTestRepo(t *testing.T, dir string) {
	t.Helper()
	cmds := [][]string{
		{"git", "-C", dir, "init", "-b", "main"},
		{"git", "-C", dir, "config", "user.email", "test@example.com"},
		{"git", "-C", dir, "config", "user.name", "Test User"},
	}
	for _, c := range cmds {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v failed: %v (%s)", c, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][]string{
		{"git", "-C", dir, "add", "README.md", ".gitignore"},
		{"git", "-C", dir, "commit", "-m", "initial commit"},
		{"git", "-C", dir, "remote", "add", "origin", "https://example.com/org/repo.git"},
	} {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v failed: %v (%s)", c, err, string(out))
		}
	}
}

func TestResolveArchiveRootMissingOneDrive(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("AM_ARCHIVE_DIR", "")

	if _, err := ResolveArchiveRoot(); err == nil {
		t.Fatalf("expected error when ~/OneDrive is missing")
	}

	custom := filepath.Join(fakeHome, "CustomBackup")
	t.Setenv("AM_ARCHIVE_DIR", custom)
	got, err := ResolveArchiveRoot()
	if err != nil {
		t.Fatalf("unexpected error with AM_ARCHIVE_DIR: %v", err)
	}
	if got != custom {
		t.Fatalf("expected %q, got %q", custom, got)
	}
}

func TestArchiveAndUnarchiveRoundTrip(t *testing.T) {
	tmpBase := t.TempDir()
	worksRoot := filepath.Join(tmpBase, "Works")
	archiveRoot := filepath.Join(tmpBase, "OneDrive", "Backup", "git")
	repoDir := filepath.Join(worksRoot, "2-scripts", "demo")

	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repoDir)

	t.Setenv("HOME", tmpBase)
	t.Setenv("AM_WORKS_ROOT", worksRoot)
	t.Setenv("AM_ARCHIVE_DIR", archiveRoot)

	cfg, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	ws := &workspace.Info{
		RepoRoot:  repoDir,
		RelPath:   "2-scripts/demo",
		Branch:    "main",
		IsGitRepo: true,
	}
	mgr := New(runner.New(false, true), ws, cfg)

	// 1. 脏工作区应被拦截
	if err := os.WriteFile(filepath.Join(repoDir, "dirty.txt"), []byte("uncommitted"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Archive(ArchiveOptions{Force: true, Purge: true, WithIgnored: true}); err == nil {
		t.Fatalf("expected archive to block on untracked dirty file")
	}
	_ = os.Remove(filepath.Join(repoDir, "dirty.txt"))

	// 2. 正常归档 (-f + --purge + --with-ignored)
	if err := mgr.Archive(ArchiveOptions{Force: true, Purge: true, WithIgnored: true}); err != nil {
		t.Fatalf("Archive failed: %v", err)
	}

	// 验证最后一级目录保留且完全干净为空
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		t.Fatalf("expected preserved empty directory %q, got err: %v", repoDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries inside %q, got %d", repoDir, len(entries))
	}

	// 验证归档文件生成
	versions, err := scanArchivedVersions(filepath.Join(archiveRoot, "2-scripts", "demo"))
	if err != nil || len(versions) != 1 {
		t.Fatalf("expected 1 archived version, got %v (err: %v)", versions, err)
	}
	if versions[0].IgnoredPath == "" {
		t.Fatalf("expected .ignored.tar.gz to be created")
	}

	// 3. 在保留的空目录中执行 Unarchive 恢复
	wsAfter := &workspace.Info{
		RepoRoot:  repoDir,
		RelPath:   "2-scripts/demo",
		IsGitRepo: false,
	}
	mgrRestore := New(runner.New(false, true), wsAfter, cfg)
	if err := mgrRestore.Unarchive(UnarchiveOptions{}); err != nil {
		t.Fatalf("Unarchive failed: %v", err)
	}

	// 验证 README.md 与 ignored .env 已恢复，且 origin URL 还原为原地址
	if _, err := os.Stat(filepath.Join(repoDir, "README.md")); err != nil {
		t.Fatalf("expected README.md restored: %v", err)
	}
	envBytes, err := os.ReadFile(filepath.Join(repoDir, ".env"))
	if err != nil || string(envBytes) != "SECRET=123\n" {
		t.Fatalf("expected .env restored with original content, got %q (err: %v)", string(envBytes), err)
	}
	remoteURL, err := gitOutput(repoDir, "remote", "get-url", "origin")
	if err != nil || strings.TrimSpace(remoteURL) != "https://example.com/org/repo.git" {
		t.Fatalf("expected original origin URL restored, got %q (err: %v)", remoteURL, err)
	}
}

func TestBundleBackupOnlyModeAndNonTTYConfirmGuard(t *testing.T) {
	tmpBase := t.TempDir()
	worksRoot := filepath.Join(tmpBase, "Works")
	archiveRoot := filepath.Join(tmpBase, "OneDrive", "Backup", "git")
	repoDir := filepath.Join(worksRoot, "2-scripts", "backup_demo")

	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repoDir)

	t.Setenv("HOME", tmpBase)
	t.Setenv("AM_WORKS_ROOT", worksRoot)
	t.Setenv("AM_ARCHIVE_DIR", archiveRoot)

	cfg, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	ws := &workspace.Info{
		RepoRoot:  repoDir,
		RelPath:   "2-scripts/backup_demo",
		Branch:    "main",
		IsGitRepo: true,
	}
	mgr := New(runner.New(false, true), ws, cfg)

	// 1. archive 无 -f 在非交互模式下应被拒绝
	if err := mgr.Archive(ArchiveOptions{}); err == nil {
		t.Fatalf("expected archive without -f to fail in non-interactive mode")
	}

	// 2. bundle (BackupOnly) 无需 -f 即可直接备份，且不删除本地目录（即使有脏文件也可备份历史）
	if err := os.WriteFile(filepath.Join(repoDir, "notes.txt"), []byte("wip"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Archive(ArchiveOptions{BackupOnly: true}); err != nil {
		t.Fatalf("BackupOnly bundle failed: %v", err)
	}

	// 本地目录与文件应完好无损
	if _, err := os.Stat(filepath.Join(repoDir, "README.md")); err != nil {
		t.Fatalf("expected README.md untouched after bundle: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "notes.txt")); err != nil {
		t.Fatalf("expected notes.txt untouched after bundle: %v", err)
	}

	// OneDrive 备份目录应已生成 bundle
	versions, err := scanArchivedVersions(filepath.Join(archiveRoot, "2-scripts", "backup_demo"))
	if err != nil || len(versions) != 1 {
		t.Fatalf("expected 1 bundle version, got %v (err: %v)", versions, err)
	}
}

func TestRemoteNodeBlocker(t *testing.T) {
	cases := []struct {
		name     string
		res      *compare.NodeCompareResult
		wantSub  string
		wantNone bool
	}{
		{
			name: "evacuated_or_missing_workspace_is_cleared",
			res: &compare.NodeCompareResult{
				Node:            "macmini",
				RemotePath:      "~/Works/3-docs/jobs/job-seeking",
				WorkspaceExists: false,
				ErrorMessage:    "remote workspace does not exist at ~/Works/3-docs/jobs/job-seeking",
			},
			wantNone: true,
		},
		{
			name: "unreachable_node_blocks",
			res: &compare.NodeCompareResult{
				Node:            "macmini",
				WorkspaceExists: false,
				ErrorMessage:    "failed to reach node macmini: connection refused",
			},
			wantSub: "unreachable",
		},
		{
			name: "existing_workspace_blocks",
			res: &compare.NodeCompareResult{
				Node:            "macmini",
				RemotePath:      "~/Works/3-docs/jobs/job-seeking",
				WorkspaceExists: true,
			},
			wantSub: "workspace still exists",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := remoteNodeBlocker("macmini", tc.res)
			if tc.wantNone {
				if got != "" {
					t.Fatalf("expected no blocker, got %q", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("expected blocker containing %q, got %q", tc.wantSub, got)
			}
		})
	}
}
