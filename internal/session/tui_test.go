package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTranscriptTurns(t *testing.T) {
	tmpDir := t.TempDir()
	fpath := filepath.Join(tmpDir, "transcript.jsonl")

	content := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-11-09T13:12:16Z","content":"Hello please inspect git commits"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-11-09T13:12:18Z","thinking":"Analyzing git status","tool_calls":[{"name":"run_command","args":{"CommandLine":"git status"}}]}
{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-11-09T13:12:20Z","content":"On branch main\nNothing to commit"}
`
	if err := os.WriteFile(fpath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	turns := parseTranscriptTurns(fpath, "Antigravity", "commit")
	if len(turns) != 3 {
		t.Fatalf("expected 3 turns, got %d", len(turns))
	}

	if !turns[0].HasMatch {
		t.Fatalf("expected turn 0 to match 'commit'")
	}
	if turns[0].Type != "USER_INPUT" {
		t.Fatalf("expected USER_INPUT, got %s", turns[0].Type)
	}

	if turns[1].HasMatch {
		t.Fatalf("expected turn 1 not to match 'commit'")
	}
	if len(turns[1].ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(turns[1].ToolCalls))
	}

	if !turns[2].HasMatch {
		t.Fatalf("expected turn 2 to match 'commit'")
	}
}

func TestFormatTurnHeaderAndContent(t *testing.T) {
	turn := TurnInfo{
		Index:     13,
		LineNum:   14,
		Type:      "PLANNER_RESPONSE",
		Source:    "MODEL",
		Timestamp: "2026-11-09 21:13:00",
		Thinking:  "Thinking about commits",
		Content:   "Committing all staged files",
		ToolCalls: []string{"git_commit(message='feat: test')"},
		HasMatch:  true,
	}

	hdrMatch := formatTurnHeader(13, turn, true, 80)
	if !strings.Contains(hdrMatch, "MATCH TARGET") {
		t.Fatalf("expected MATCH TARGET in match header, got: %s", hdrMatch)
	}

	hdrNonMatch := formatTurnHeader(13, turn, false, 80)
	if strings.Contains(hdrNonMatch, "MATCH TARGET") {
		t.Fatalf("did not expect MATCH TARGET in non-match header, got: %s", hdrNonMatch)
	}

	lines := formatTurnContent(turn, "commit", true)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Thinking:") {
		t.Fatalf("expected Thinking section in content, got: %s", joined)
	}
	if !strings.Contains(joined, "Tool Invocations:") {
		t.Fatalf("expected Tool Invocations section, got: %s", joined)
	}
}

func TestTUIModelNavigation(t *testing.T) {
	model := &TUIModel{
		CurrentScreen: screenSessions,
		Report: GrepReport{
			Matches: []SessionMatch{
				{Title: "Session 1", Matches: []SnippetMatch{{LineNum: 10}, {LineNum: 20}}},
				{Title: "Session 2", Matches: []SnippetMatch{{LineNum: 30}}},
			},
		},
		SelectedSession: 0,
		SelectedMatch:   0,
	}

	model.moveSelection(1)
	if model.SelectedSession != 1 {
		t.Fatalf("expected selectedSession=1, got %d", model.SelectedSession)
	}

	// Protect against out-of-bounds navigation.
	model.moveSelection(5)
	if model.SelectedSession != 1 {
		t.Fatalf("expected clamped selectedSession=1, got %d", model.SelectedSession)
	}

	model.moveSelection(-1)
	if model.SelectedSession != 0 {
		t.Fatalf("expected selectedSession=0, got %d", model.SelectedSession)
	}

	// Navigate the matches view.
	model.CurrentScreen = screenMatches
	model.moveSelection(1)
	if model.SelectedMatch != 1 {
		t.Fatalf("expected selectedMatch=1, got %d", model.SelectedMatch)
	}

	// Wrap navigation at the ends.
	model.jumpMatch(1)
	if model.SelectedMatch != 0 {
		t.Fatalf("expected wrapped selectedMatch=0, got %d", model.SelectedMatch)
	}
}
