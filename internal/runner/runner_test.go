package runner

import (
	"strings"
	"testing"
)

func TestLocalRunner(t *testing.T) {
	r := New(false, false)
	res, err := r.RunLocal("", "echo", "hello", "am")
	if err != nil {
		t.Fatalf("RunLocal failed: %v", err)
	}
	if res.Stdout != "hello am" {
		t.Errorf("expected 'hello am', got %q", res.Stdout)
	}
}

func TestLocalRunnerPipe(t *testing.T) {
	r := New(false, false)
	reader := strings.NewReader("piped data test")
	res, err := r.RunLocalStreamInPipe("", reader, "cat")
	if err != nil {
		t.Fatalf("RunLocalStreamInPipe failed: %v", err)
	}
	if res.Stdout != "piped data test" {
		t.Errorf("expected 'piped data test', got %q", res.Stdout)
	}
}
