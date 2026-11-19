package remotessh

import (
	"strings"
	"testing"
)

func TestBuildSSHArgs_POSIX(t *testing.T) {
	tests := []struct {
		name        string
		node        string
		relPath     string
		remoteCmd   string
		expectFlagT bool
		containPath string
		containCmd  string
	}{
		{
			name:        "interactive with relPath",
			node:        "node-a",
			relPath:     "1-playground/demo",
			remoteCmd:   "",
			expectFlagT: true,
			containPath: "~/Works/1-playground/demo",
			containCmd:  "exec ${SHELL:-bash} -l -i",
		},
		{
			name:        "interactive root works",
			node:        "node-b",
			relPath:     "",
			remoteCmd:   "",
			expectFlagT: true,
			containPath: "cd ~/Works",
			containCmd:  "exec ${SHELL:-bash} -l -i",
		},
		{
			name:        "command with relPath",
			node:        "node-a",
			relPath:     "1-playground/demo",
			remoteCmd:   "git status",
			expectFlagT: false,
			containPath: "~/Works/1-playground/demo",
			containCmd:  "git status",
		},
		{
			name:        "command root works",
			node:        "node-a",
			relPath:     "",
			remoteCmd:   "ls -la",
			expectFlagT: false,
			containPath: "cd ~/Works",
			containCmd:  "ls -la",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bin, args, err := BuildSSHArgs(tt.node, tt.relPath, false, tt.remoteCmd)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if bin == "" {
				t.Errorf("expected non-empty ssh binary path")
			}
			hasT := false
			hasA := false
			for _, a := range args {
				if a == "-t" {
					hasT = true
				}
				if a == "-A" {
					hasA = true
				}
			}
			if !hasA {
				t.Errorf("expected -A flag for SSH agent forwarding in all cases")
			}
			if hasT != tt.expectFlagT {
				t.Errorf("expected -t = %v, got %v", tt.expectFlagT, hasT)
			}
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, tt.containPath) {
				t.Errorf("expected args to contain %q, got: %s", tt.containPath, joined)
			}
			if !strings.Contains(joined, tt.containCmd) {
				t.Errorf("expected args to contain %q, got: %s", tt.containCmd, joined)
			}
			if !strings.Contains(joined, ".bashrc") {
				t.Errorf("expected args to contain environment loader (.bashrc), got: %s", joined)
			}
		})
	}
}

func TestBuildSSHArgs_Windows(t *testing.T) {
	bin, args, err := BuildSSHArgs("win-node", "project/sub", true, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if bin == "" {
		t.Errorf("expected non-empty ssh binary path")
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-t") {
		t.Errorf("expected -t flag for interactive Windows session")
	}
	if !strings.Contains(joined, "-A") {
		t.Errorf("expected -A flag for Windows session")
	}
	if !strings.Contains(joined, "C:/Works/project/sub") {
		t.Errorf("expected Windows path C:/Works/project/sub, got: %s", joined)
	}
	if !strings.Contains(joined, "$PROFILE") {
		t.Errorf("expected $PROFILE loading for Windows session, got: %s", joined)
	}

	// Command mode
	_, cmdArgs, err := BuildSSHArgs("win-node", "project/sub", true, "dir")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cmdJoined := strings.Join(cmdArgs, " ")
	if strings.Contains(cmdJoined, "-t") {
		t.Errorf("did not expect -t flag for Windows command mode")
	}
	if !strings.Contains(cmdJoined, "dir") {
		t.Errorf("expected command 'dir' in args: %s", cmdJoined)
	}
	if !strings.Contains(cmdJoined, "$PROFILE") {
		t.Errorf("expected $PROFILE loading in command mode, got: %s", cmdJoined)
	}
}

func TestBuildSSHArgs_EmptyNode(t *testing.T) {
	_, _, err := BuildSSHArgs("", "project", false, "")
	if err == nil {
		t.Errorf("expected error for empty node, got nil")
	}
}
