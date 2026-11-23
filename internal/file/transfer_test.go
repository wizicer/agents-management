package file

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func writeTestFile(t *testing.T, root, rel, body string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestSelectionAndLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, root, "data/one.csv", "123")
	writeTestFile(t, root, "data/deep/two.csv", "12345")
	writeTestFile(t, root, ".git/config", "private")
	writeTestFile(t, outside, "external.csv", "external")
	for name, target := range map[string]string{"alias": outside, "loop": root, "broken": filepath.Join(root, "missing")} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := scanLocal(root, false)
	if err != nil {
		t.Fatal(err)
	}
	files, err := selectFiles(entries, []string{"data/*.csv"})
	if err != nil || len(files) != 1 || files[0].RelPath != "data/one.csv" {
		t.Fatalf("direct pattern: %v %v", files, err)
	}
	files, err = selectFiles(entries, []string{"*.csv", "data/one.csv"})
	if err != nil || len(files) != 2 {
		t.Fatalf("recursive pattern/dedup: %v %v", files, err)
	}
	files, err = selectFiles(entries, []string{"alias", "broken"})
	if err != nil || len(files) != 0 {
		t.Fatalf("skip links: %v %v", files, err)
	}
	entries, err = scanLocal(root, true)
	if err != nil {
		t.Fatal(err)
	}
	files, err = selectFiles(entries, []string{"alias"})
	if err != nil || len(files) != 1 || files[0].SizeBytes != 8 {
		t.Fatalf("follow outside link: %v %v", files, err)
	}
	for _, name := range []string{"loop", "broken"} {
		if _, err := selectFiles(entries, []string{name}); err == nil {
			t.Fatalf("expected link error for %s", name)
		}
	}
	if _, err := selectFiles(entries, []string{"data", "missing"}); err == nil {
		t.Fatal("missing selection must fail")
	}
}

func TestPOSIXInventoryMatchesLocal(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "nested/quote' $().csv", "hello")
	writeTestFile(t, root, ".git/config", "secret")
	if err := os.Symlink("nested", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	mgr := New(runner.New(false, true), &workspace.Info{RelPath: "test"})
	works := t.TempDir()
	if err := os.Symlink(root, filepath.Join(works, "test")); err != nil {
		t.Fatal(err)
	}
	for _, follow := range []bool{false, true} {
		cmd := exec.Command("sh", "-c", mgr.posixScanScript(follow))
		cmd.Env = append(os.Environ(), "AM_WORKS_ROOT="+works)
		raw, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		remote, err := parseInventory(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		local, err := scanLocal(root, follow)
		if err != nil {
			t.Fatal(err)
		}
		for _, pattern := range []string{"nested", "alias", "*.csv"} {
			a, ae := selectFiles(local, []string{pattern})
			b, be := selectFiles(remote, []string{pattern})
			if (ae == nil) != (be == nil) || !reflect.DeepEqual(a, b) {
				t.Fatalf("follow=%v pattern=%s local=%v/%v remote=%v/%v", follow, pattern, a, ae, b, be)
			}
		}
		if follow {
			if _, err := selectFiles(remote, []string{"loop"}); err == nil {
				t.Fatal("remote cycle must fail")
			}
		}
	}
}

func TestInventoryRejectsUnsafeInput(t *testing.T) {
	for _, raw := range []string{"F\x001\x00../escape\x00", "F\x00bad\x00ok\x00", "F\x001\x00.git/config\x00", "F\x001\x00ok", "F\x001\x00bad\nname\x00"} {
		if _, err := parseInventory(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

// A local SSH adapter exercises the actual scanner, tar/rsync processes, quoting,
// size gates, and destination layout without touching any configured remote node.
func TestTransferRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar unavailable")
	}
	for _, proto := range []string{"tar", "rsync"} {
		t.Run(proto, func(t *testing.T) {
			if _, err := exec.LookPath(proto); err != nil {
				t.Skip(proto + " unavailable")
			}
			local, remote, bin := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("HOME", t.TempDir())
			t.Setenv("AM_TEST_REMOTE_ROOT", remote)
			ssh := `#!/bin/sh
export AM_WORKS_ROOT="$AM_TEST_REMOTE_ROOT"
shift
exec /bin/sh -c "$*"
`
			if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(ssh), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			name := "nested/space ' $(echo unsafe).csv"
			writeTestFile(t, local, name, "contents")
			writeTestFile(t, local, "large.csv", "oversized")
			outside := t.TempDir()
			writeTestFile(t, outside, "linked.csv", "linked")
			if err := os.Symlink(outside, filepath.Join(local, "alias")); err != nil {
				t.Fatal(err)
			}
			mgr := New(runner.New(false, true), &workspace.Info{RepoRoot: local, RelPath: "project ' space"})
			opts := SyncOptions{Direction: "push", Node: "test-node", Paths: []string{filepath.Join(local, "*.csv")}, Proto: proto, MaxSize: "8"}
			if err := mgr.Sync(opts); err == nil {
				t.Fatal("size gate must reject before writing")
			}
			if _, err := os.Stat(filepath.Join(remote, mgr.WS.RelPath)); !os.IsNotExist(err) {
				t.Fatal("size gate created destination")
			}
			opts.SkipLarge = true
			opts.FollowSymlinks = true
			opts.DryRun = true
			if err := mgr.Sync(opts); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(remote, mgr.WS.RelPath)); !os.IsNotExist(err) {
				t.Fatal("dry run created destination")
			}
			opts.DryRun = false
			if err := mgr.Sync(opts); err != nil {
				t.Fatal(err)
			}
			for _, rel := range []string{name, "alias/linked.csv"} {
				data, err := os.ReadFile(filepath.Join(remote, mgr.WS.RelPath, rel))
				if err != nil || len(data) == 0 {
					t.Fatalf("push %s: %q %v", rel, data, err)
				}
			}
			if _, err := os.Stat(filepath.Join(remote, mgr.WS.RelPath, "large.csv")); !os.IsNotExist(err) {
				t.Fatal("oversized file transferred")
			}
			if err := os.Remove(filepath.Join(local, name)); err != nil {
				t.Fatal(err)
			}
			opts.Direction = "pull"
			opts.Paths = []string{filepath.Join(local, "nested/*.csv")}
			if err := mgr.Sync(opts); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(local, name))
			if err != nil || string(data) != "contents" {
				t.Fatalf("pull: %q %v", data, err)
			}
			// Destination links must not redirect writes outside the workspace.
			if err := os.RemoveAll(filepath.Join(local, "nested")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(local, "nested")); err != nil {
				t.Fatal(err)
			}
			if err := mgr.Sync(opts); err == nil || !strings.Contains(err.Error(), "destination contains symbolic link") {
				t.Fatalf("destination link: %v", err)
			}
		})
	}
}
