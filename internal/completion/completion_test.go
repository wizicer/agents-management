package completion

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenZshCompletion(t *testing.T) {
	script := GenZshCompletion()
	if !strings.Contains(script, "#compdef am") {
		t.Fatalf("expected #compdef am in zsh completion")
	}
	if !strings.Contains(script, "compdef _am am") {
		t.Fatalf("expected compdef _am am in zsh completion")
	}
	if !strings.Contains(script, "_am_nodes") {
		t.Fatalf("expected _am_nodes helper in zsh completion")
	}
}

func TestGenBashCompletion(t *testing.T) {
	script := GenBashCompletion()
	if !strings.Contains(script, "complete -F _am_completion am") {
		t.Fatalf("expected complete -F _am_completion am in bash completion")
	}
	if !strings.Contains(script, "_am_get_nodes") {
		t.Fatalf("expected _am_get_nodes in bash completion")
	}
}

func TestUpdateAndRemoveShellConfigFile(t *testing.T) {
	tmpDir := t.TempDir()
	testCfg := filepath.Join(tmpDir, ".zshrc")

	// Start with existing user configuration.
	initialData := "export PATH=$HOME/bin:$PATH\nalias ll='ls -la'\n"
	if err := os.WriteFile(testCfg, []byte(initialData), 0644); err != nil {
		t.Fatal(err)
	}

	blockStart := "# >>> test marker >>>"
	blockEnd := "# <<< test marker <<<"
	blockContent := "# >>> test marker >>>\necho 'loaded'\n# <<< test marker <<<\n"

	// 1. Install the block for the first time.
	modified, err := updateShellConfigFile(testCfg, blockStart, blockEnd, blockContent, false)
	if err != nil {
		t.Fatalf("expected nil error on first update, got %v", err)
	}
	if !modified {
		t.Fatalf("expected modified=true on first update")
	}

	contentAfterFirst, err := os.ReadFile(testCfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contentAfterFirst), "export PATH=$HOME/bin:$PATH") {
		t.Fatalf("original content was corrupted")
	}
	if !strings.Contains(string(contentAfterFirst), "echo 'loaded'") {
		t.Fatalf("block was not injected")
	}

	// 2. Verify that updating again is idempotent.
	modifiedSecond, err := updateShellConfigFile(testCfg, blockStart, blockEnd, blockContent, false)
	if err != nil {
		t.Fatal(err)
	}
	if modifiedSecond {
		t.Fatalf("expected modified=false on identical content update")
	}

	contentAfterSecond, _ := os.ReadFile(testCfg)
	if strings.Count(string(contentAfterSecond), blockStart) != 1 {
		t.Fatalf("expected exactly 1 marker block, found %d", strings.Count(string(contentAfterSecond), blockStart))
	}

	// 3. Remove the installed block.
	removed, err := removeBlockFromFile(testCfg, blockStart, blockEnd, false)
	if err != nil {
		t.Fatalf("expected nil error on remove, got %v", err)
	}
	if !removed {
		t.Fatalf("expected removed=true")
	}

	contentAfterRemove, _ := os.ReadFile(testCfg)
	if strings.Contains(string(contentAfterRemove), blockStart) {
		t.Fatalf("marker block was not removed")
	}
	if !strings.Contains(string(contentAfterRemove), "export PATH=$HOME/bin:$PATH") {
		t.Fatalf("original content was unexpectedly removed during block cleanup")
	}
}

func TestRunInstallIsolated(t *testing.T) {
	// Test in an isolated environment.
	fakeHome := t.TempDir()
	origHome := os.Getenv("HOME")
	defer os.Setenv("HOME", origHome)
	os.Setenv("HOME", fakeHome)

	// Create .zshrc before installation.
	zshrc := filepath.Join(fakeHome, ".zshrc")
	_ = os.WriteFile(zshrc, []byte("# My custom zshrc\n"), 0644)

	opts := InstallOptions{
		InstallZsh:  true,
		InstallBash: true,
	}

	res, err := RunInstall(opts)
	if err != nil {
		t.Fatalf("RunInstall failed: %v", err)
	}

	if len(res.GeneratedFiles) < 2 {
		t.Fatalf("expected at least 2 generated completion files, got %v", res.GeneratedFiles)
	}

	// Verify that generated files exist.
	zshFile := filepath.Join(fakeHome, ".config", "agents-management", "completion.zsh")
	if _, err := os.Stat(zshFile); err != nil {
		t.Fatalf("completion.zsh was not created: %v", err)
	}

	bashFile := filepath.Join(fakeHome, ".config", "agents-management", "completion.bash")
	if _, err := os.Stat(bashFile); err != nil {
		t.Fatalf("completion.bash was not created: %v", err)
	}

	// Verify the .zshrc integration block.
	zshrcData, _ := os.ReadFile(zshrc)
	if !strings.Contains(string(zshrcData), "completion.zsh") {
		t.Fatalf(".zshrc does not contain completion source line:\n%s", string(zshrcData))
	}

	// Test uninstallation.
	uninstOpts := InstallOptions{
		Uninstall: true,
	}
	uninstRes, err := RunInstall(uninstOpts)
	if err != nil {
		t.Fatalf("RunInstall uninstall failed: %v", err)
	}
	if len(uninstRes.UninstalledConfigs) == 0 {
		t.Fatalf("expected uninstalled items, got empty")
	}

	// Verify that uninstallation restores .zshrc.
	cleanedZshrcData, _ := os.ReadFile(zshrc)
	if strings.Contains(string(cleanedZshrcData), "completion.zsh") {
		t.Fatalf(".zshrc still contains completion block after uninstall:\n%s", string(cleanedZshrcData))
	}
}
