package ui

import (
	"strings"
	"testing"
)

func TestColorWrapping(t *testing.T) {
	SetColorEnabled(true)
	defer SetColorEnabled(checkColorSupport())

	redText := Red("error")
	if !strings.HasPrefix(redText, "\033[31m") || !strings.HasSuffix(redText, "\033[0m") {
		t.Errorf("expected ANSI escape wrapping for Red, got %q", redText)
	}

	badge := Badge("Branch", "main != dev", "magenta")
	if !strings.Contains(badge, "[Branch: main != dev]") || !strings.Contains(badge, "\033[1;35m") {
		t.Errorf("unexpected badge output: %q", badge)
	}

	SetColorEnabled(false)
	plain := Red("error")
	if plain != "error" {
		t.Errorf("expected plain text when color disabled, got %q", plain)
	}
}
