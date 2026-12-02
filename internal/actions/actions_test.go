package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanPriorityDeduplicationAndMultiSource(t *testing.T) {
	dir := t.TempDir()

	// 1. .vscode/settings.json with JSONC comments, trailing commas, and $(icon)
	if err := os.MkdirAll(filepath.Join(dir, ".vscode"), 0755); err != nil {
		t.Fatal(err)
	}
	settings := `{
  // VS Code actionButtons config
  "actionButtons": {
    "loadNpmCommands": false,
    "commands": [
      {
        "name": "$(debug) Dev",
        "command": "npm run dev",
        "singleInstance": true,
      },
      {
        "name": "$(tools) Build",
        "command": "npm run build",
      },
    ],
  },
}`
	if err := os.WriteFile(filepath.Join(dir, ".vscode", "settings.json"), []byte(settings), 0644); err != nil {
		t.Fatal(err)
	}

	// 2. package.json: "dev" and "build" should be deduplicated; "lint" should appear under NPM
	pkg := `{"scripts": {"dev": "vite", "build": "vite build", "lint": "eslint ."}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0644); err != nil {
		t.Fatal(err)
	}

	// 3. Makefile
	mk := ".PHONY: test\ntest:\n\techo test\nclean:\n\trm -rf dist\n"
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(mk), 0644); err != nil {
		t.Fatal(err)
	}

	// 4. Cargo.toml + src/bin/cli.rs + examples/demo.rs
	cargo := `[package]
name = "demo"
version = "0.1.0"

[[bin]]
name = "server"

[[example]]
name = "quick"
`
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte(cargo), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "bin", "cli.rs"), []byte("fn main() {}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "examples"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "examples", "demo.rs"), []byte("fn main() {}"), 0644); err != nil {
		t.Fatal(err)
	}

	// 5. Go module + cmd/tool
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.22\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "tool"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd", "tool", "main.go"), []byte("package main\nfunc main() {}"), 0644); err != nil {
		t.Fatal(err)
	}

	actions, err := Scan(dir)
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(actions) < 10 {
		t.Fatalf("expected >= 10 actions, got %d", len(actions))
	}

	// First two must be VS Code actionButtons with cleaned names
	if actions[0].Source != "VS Code" || actions[0].Name != "Dev" || !actions[0].SingleInstance {
		t.Fatalf("unexpected first action: %+v", actions[0])
	}
	if actions[1].Source != "VS Code" || actions[1].Name != "Build" {
		t.Fatalf("unexpected second action: %+v", actions[1])
	}

	// Verify deduplication: "npm run dev" must appear only once
	devCount := 0
	var cmds []string
	for _, a := range actions {
		cmds = append(cmds, a.Command)
		if a.Command == "npm run dev" {
			devCount++
		}
	}
	if devCount != 1 {
		t.Fatalf("expected npm run dev once (deduplicated), got %d; cmds=%v", devCount, cmds)
	}

	joined := strings.Join(cmds, "\n")
	for _, want := range []string{
		"make test",
		"make clean",
		"npm run lint",
		"cargo check",
		"cargo run --bin server",
		"cargo run --bin cli",
		"cargo run --example quick",
		"cargo run --example demo",
		"go run ./cmd/tool",
		"go test ./...",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected command %q in scanned actions:\n%s", want, joined)
		}
	}
}

func TestManagerLifecycleAndSingleInstance(t *testing.T) {
	mgr := NewManager()
	defer mgr.StopAll()

	// 1. Short-lived task captures stdout and exits 0
	t1 := mgr.Start(Action{Name: "echo", Command: "echo hello-actions"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st, _, _, _, _ := t1.Snapshot()
		if st == StatusExited {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, code, _, _, lines := t1.Snapshot()
	if st != StatusExited || code != 0 {
		t.Fatalf("expected StatusExited code 0, got st=%v code=%d", st, code)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "hello-actions") {
		t.Fatalf("expected output to contain hello-actions, lines=%v", lines)
	}

	// 2. SingleInstance reuses running task
	longAct := Action{Name: "sleep", Command: "sleep 5", SingleInstance: true}
	t2a := mgr.Start(longAct)
	t2b := mgr.Start(longAct)
	if t2a.ID != t2b.ID {
		t.Fatalf("expected SingleInstance to return same task ID (%d != %d)", t2a.ID, t2b.ID)
	}
	if !mgr.Kill(t2a.ID) {
		t.Fatal("expected Kill to succeed on running task")
	}
}

func TestParseInputSeqMouseAndKeys(t *testing.T) {
	ev, n := parseInputSeq([]byte("\x1b[<0;15;8M"))
	if ev.key != "mouse" || ev.btn != 0 || ev.mouseX != 15 || ev.mouseY != 8 || ev.isMove || n != 10 {
		t.Fatalf("unexpected mouse parse: %+v (n=%d)", ev, n)
	}

	ev2, _ := parseInputSeq([]byte("\x1b[Z"))
	if ev2.key != "shift+tab" {
		t.Fatalf("expected shift+tab, got %+v", ev2)
	}
}
