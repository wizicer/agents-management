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

// InstallOptions 定义自动补全安装选项
type InstallOptions struct {
	InstallZsh  bool
	InstallBash bool
	DryRun      bool
	Uninstall   bool
}

// InstallResult 记录安装/卸载的操作结果
type InstallResult struct {
	GeneratedFiles     []string
	ModifiedConfigs    []string
	UninstalledConfigs []string
	Warnings           []string
}

// RunInstall 执行补全安装或卸载
func RunInstall(opts InstallOptions) (*InstallResult, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get user home directory: %w", err)
	}

	res := &InstallResult{}
	configDir := filepath.Join(home, ".config", "agents-management")
	zshCompPath := filepath.Join(configDir, "completion.zsh")
	bashCompPath := filepath.Join(configDir, "completion.bash")

	// 1. 卸载流程
	if opts.Uninstall {
		return runUninstall(home, zshCompPath, bashCompPath, opts.DryRun)
	}

	// 若未明确指定 shell，则默认同时为 zsh 和 bash 安装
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

	// 2. 写入 Zsh 补全脚本
	if installZsh {
		if opts.DryRun {
			res.GeneratedFiles = append(res.GeneratedFiles, zshCompPath+" (dry-run)")
		} else {
			if err := os.WriteFile(zshCompPath, []byte(GenZshCompletion()), 0644); err != nil {
				return nil, fmt.Errorf("failed to write %s: %w", zshCompPath, err)
			}
			res.GeneratedFiles = append(res.GeneratedFiles, zshCompPath)
		}

		// 配置 ~/.zshrc
		zshrcPath := filepath.Join(home, ".zshrc")
		modified, err := updateShellConfigFile(zshrcPath, zshBlockStart, zshBlockEnd, zshBlockBody, opts.DryRun)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("failed to configure %s: %v", zshrcPath, err))
		} else if modified {
			res.ModifiedConfigs = append(res.ModifiedConfigs, zshrcPath)
		}

		// 尝试同步到 ~/.zfunc/_am 或 ~/.zsh/completion/_am (如果目录存在)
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

	// 3. 写入 Bash 补全脚本
	if installBash {
		if opts.DryRun {
			res.GeneratedFiles = append(res.GeneratedFiles, bashCompPath+" (dry-run)")
		} else {
			if err := os.WriteFile(bashCompPath, []byte(GenBashCompletion()), 0644); err != nil {
				return nil, fmt.Errorf("failed to write %s: %w", bashCompPath, err)
			}
			res.GeneratedFiles = append(res.GeneratedFiles, bashCompPath)
		}

		// 寻找要配置的 Bash 启动文件
		bashTarget := selectBashConfigFile(home)
		modified, err := updateShellConfigFile(bashTarget, zshBlockStart, zshBlockEnd, bashBlockBody, opts.DryRun)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("failed to configure %s: %v", bashTarget, err))
		} else if modified {
			res.ModifiedConfigs = append(res.ModifiedConfigs, bashTarget)
		}

		// 尝试同步到 ~/.bash_completion.d/am (如果目录存在)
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

// runUninstall 卸载配置文件与补全脚本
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

// updateShellConfigFile 幂等地向 shell 配置文件中注入或更新标记代码块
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
		// 已存在标记块，判断是否需要更新
		existingBlock := newContent[startIdx : endIdx+len(endMarker)]
		cleanBlockContent := strings.TrimRight(blockContent, "\n")
		if strings.TrimSpace(existingBlock) == strings.TrimSpace(cleanBlockContent) {
			return false, nil // 内容已是最新，无须写入
		}
		newContent = newContent[:startIdx] + cleanBlockContent + newContent[endIdx+len(endMarker):]
	} else {
		// 不存在标记块，追加到文件末尾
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

// removeBlockFromFile 从文件中移除指定起止标记的代码块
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

	// 寻找标记块末尾换行符
	cutEnd := endIdx + len(endMarker)
	if cutEnd < len(content) && content[cutEnd] == '\n' {
		cutEnd++
	}

	// 寻找标记块前置多余空行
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

// selectBashConfigFile 选择最适宜的 Bash 配置文件
func selectBashConfigFile(home string) string {
	profile := filepath.Join(home, ".bash_profile")
	bashrc := filepath.Join(home, ".bashrc")

	// 若 .bash_profile 存在且 .bashrc 不存在 (常见于 macOS)，优先使用 .bash_profile
	if _, err := os.Stat(profile); err == nil {
		if _, err2 := os.Stat(bashrc); os.IsNotExist(err2) {
			return profile
		}
	}

	// 若 .bashrc 存在，使用 .bashrc
	if _, err := os.Stat(bashrc); err == nil {
		return bashrc
	}

	// 两者均不存在时，默认使用 .bashrc
	return bashrc
}
