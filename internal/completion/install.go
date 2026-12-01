package completion

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	zshBlockStart  = "# >>> agents-management completion >>>"
	zshBlockEnd    = "# <<< agents-management completion <<<"
	zshBlockBody   = "# >>> agents-management completion >>>\nif [ -f \"$HOME/.config/agents-management/completion.zsh\" ]; then\n    source \"$HOME/.config/agents-management/completion.zsh\"\nfi\n# <<< agents-management completion <<<\n"
	bashBlockBody  = "# >>> agents-management completion >>>\nif [ -f \"$HOME/.config/agents-management/completion.bash\" ]; then\n    source \"$HOME/.config/agents-management/completion.bash\"\nfi\n# <<< agents-management completion <<<\n"
)

// InstallOptions configures completion installation.
type InstallOptions struct {
	InstallZsh  bool
	InstallBash bool
	DryRun      bool
	Uninstall   bool
}

// InstallResult records installation or removal results.
type InstallResult struct {
	GeneratedFiles     []string
	ModifiedConfigs    []string
	UninstalledConfigs []string
	Warnings           []string
}

// RunInstall installs or removes shell completion.
func RunInstall(opts InstallOptions) (*InstallResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get user home directory: %w", err)
	}

	res := &InstallResult{}
	configDir := filepath.Join(home, ".config", "agents-management")
	zshCompPath := filepath.Join(configDir, "completion.zsh")
	bashCompPath := filepath.Join(configDir, "completion.bash")

	// 1. Uninstall.
	if opts.Uninstall {
		return runUninstall(home, zshCompPath, bashCompPath, opts.DryRun)
	}

	// Install for both Zsh and Bash unless a shell was explicitly selected.
	installZsh := opts.InstallZsh
	installBash := opts.InstallBash
	if !installZsh && !installBash {
		installZsh = true
		installBash = true
	}

	if !opts.DryRun {
		if err := os.MkdirAll(configDir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create directory %s: %w", configDir, err)
		}
	}

	// 2. Write the Zsh completion script.
	if installZsh {
		if opts.DryRun {
			res.GeneratedFiles = append(res.GeneratedFiles, zshCompPath+" (dry-run)")
		} else {
			if err := os.WriteFile(zshCompPath, []byte(GenZshCompletion()), 0644); err != nil {
				return nil, fmt.Errorf("failed to write %s: %w", zshCompPath, err)
			}
			res.GeneratedFiles = append(res.GeneratedFiles, zshCompPath)
		}

		// Update ~/.zshrc.
		zshrcPath := filepath.Join(home, ".zshrc")
		modified, err := updateShellConfigFile(zshrcPath, zshBlockStart, zshBlockEnd, zshBlockBody, opts.DryRun)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("failed to configure %s: %v", zshrcPath, err))
		} else if modified {
			res.ModifiedConfigs = append(res.ModifiedConfigs, zshrcPath)
		}

		// Also update existing ~/.zfunc or ~/.zsh/completion directories.
		for _, extraDir := range []string{filepath.Join(home, ".zfunc"), filepath.Join(home, ".zsh", "completion")} {
			if fi, err := os.Stat(extraDir); err == nil && fi.IsDir() {
				targetFile := filepath.Join(extraDir, "_am")
				if !opts.DryRun {
					_ = os.WriteFile(targetFile, []byte(GenZshCompletion()), 0644)
				}
				res.GeneratedFiles = append(res.GeneratedFiles, targetFile)
			}
		}
	}

	// 3. Write the Bash completion script.
	if installBash {
		if opts.DryRun {
			res.GeneratedFiles = append(res.GeneratedFiles, bashCompPath+" (dry-run)")
		} else {
			if err := os.WriteFile(bashCompPath, []byte(GenBashCompletion()), 0644); err != nil {
				return nil, fmt.Errorf("failed to write %s: %w", bashCompPath, err)
			}
			res.GeneratedFiles = append(res.GeneratedFiles, bashCompPath)
		}

		// Select the Bash startup file to update.
		bashTarget := selectBashConfigFile(home)
		modified, err := updateShellConfigFile(bashTarget, zshBlockStart, zshBlockEnd, bashBlockBody, opts.DryRun)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("failed to configure %s: %v", bashTarget, err))
		} else if modified {
			res.ModifiedConfigs = append(res.ModifiedConfigs, bashTarget)
		}

		// Also update ~/.bash_completion.d/am if its directory exists.
		bashCompDir := filepath.Join(home, ".bash_completion.d")
		if fi, err := os.Stat(bashCompDir); err == nil && fi.IsDir() {
			targetFile := filepath.Join(bashCompDir, "am")
			if !opts.DryRun {
				_ = os.WriteFile(targetFile, []byte(GenBashCompletion()), 0644)
			}
			res.GeneratedFiles = append(res.GeneratedFiles, targetFile)
		}
	}

	return res, nil
}

// runUninstall removes integration blocks and completion scripts.
func runUninstall(home, zshCompPath, bashCompPath string, dryRun bool) (*InstallResult, error) {
	res := &InstallResult{}

	targets := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
	}

	for _, cfg := range targets {
		if _, err := os.Stat(cfg); err == nil {
			removed, err := removeBlockFromFile(cfg, zshBlockStart, zshBlockEnd, dryRun)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("failed to clean %s: %v", cfg, err))
			} else if removed {
				res.UninstalledConfigs = append(res.UninstalledConfigs, cfg)
			}
		}
	}

	for _, f := range []string{zshCompPath, bashCompPath} {
		if _, err := os.Stat(f); err == nil {
			if !dryRun {
				_ = os.Remove(f)
			}
			res.UninstalledConfigs = append(res.UninstalledConfigs, f)
		}
	}

	return res, nil
}

// updateShellConfigFile idempotently inserts or updates a marked shell configuration block.
func updateShellConfigFile(path, startMarker, endMarker, blockContent string, dryRun bool) (bool, error) {
	var originalContent string
	if data, err := os.ReadFile(path); err == nil {
		originalContent = string(data)
	} else if !os.IsNotExist(err) {
		return false, err
	}

	newContent := originalContent
	startIdx := strings.Index(newContent, startMarker)
	endIdx := strings.Index(newContent, endMarker)

	if startIdx != -1 && endIdx != -1 && endIdx >= startIdx {
		// Check whether the existing marked block needs an update.
		existingBlock := newContent[startIdx : endIdx+len(endMarker)]
		cleanBlockContent := strings.TrimRight(blockContent, "\n")
		if strings.TrimSpace(existingBlock) == strings.TrimSpace(cleanBlockContent) {
			return false, nil // The content is already current; no write is needed.
		}
		newContent = newContent[:startIdx] + cleanBlockContent + newContent[endIdx+len(endMarker):]
	} else {
		// Append a marked block when none exists.
		if len(newContent) > 0 && !strings.HasSuffix(newContent, "\n") {
			newContent += "\n"
		}
		newContent += "\n" + blockContent
	}

	if dryRun {
		return true, nil
	}

	if err := os.WriteFile(path, []byte(newContent), 0644); err != nil {
		return false, err
	}
	return true, nil
}

// removeBlockFromFile removes the block between the specified markers.
func removeBlockFromFile(path, startMarker, endMarker string, dryRun bool) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}

	content := string(data)
	startIdx := strings.Index(content, startMarker)
	endIdx := strings.Index(content, endMarker)

	if startIdx == -1 || endIdx == -1 || endIdx < startIdx {
		return false, nil
	}

	// Find the newline after the block.
	cutEnd := endIdx + len(endMarker)
	if cutEnd < len(content) && content[cutEnd] == '\n' {
		cutEnd++
	}

	// Find an extra blank line before the block.
	cutStart := startIdx
	if cutStart > 0 && content[cutStart-1] == '\n' {
		cutStart--
	}

	newContent := content[:cutStart] + content[cutEnd:]
	if dryRun {
		return true, nil
	}

	if err := os.WriteFile(path, []byte(newContent), 0644); err != nil {
		return false, err
	}
	return true, nil
}

// selectBashConfigFile selects the appropriate Bash startup file.
func selectBashConfigFile(home string) string {
	profile := filepath.Join(home, ".bash_profile")
	bashrc := filepath.Join(home, ".bashrc")

	// Prefer .bash_profile when it exists without .bashrc, as is common on macOS.
	if _, err := os.Stat(profile); err == nil {
		if _, err2 := os.Stat(bashrc); os.IsNotExist(err2) {
			return profile
		}
	}

	// Use .bashrc when present.
	if _, err := os.Stat(bashrc); err == nil {
		return bashrc
	}

	// Default to .bashrc when neither file exists.
	return bashrc
}
