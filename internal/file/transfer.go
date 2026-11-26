package file

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agents_management/internal/runner"
)

// validateDestination refuses existing links, including parent directories. A
// copied source link must never redirect writes outside the destination tree.
func validateDestination(root string, files []FileInfo) error {
	for _, f := range files {
		target := filepath.Join(root, filepath.FromSlash(f.RelPath))
		for current := target; ; current = filepath.Dir(current) {
			info, err := os.Lstat(current)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("destination contains symbolic link: %s", current)
			}
			if current == root || current == filepath.Dir(current) {
				break
			}
		}
	}
	return nil
}

func (m *FileManager) prepareRemoteDestination(opts SyncOptions, env *runner.NodeEnv, files []FileInfo) error {
	var res *runner.Result
	var err error
	if env.IsWindows {
		script := "$ErrorActionPreference = 'Stop'\n$root = " + m.remoteDirectory(true) + `
if (Test-Path -LiteralPath $root) {
    $rootItem = Get-Item -LiteralPath $root -Force
    if ($rootItem.Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw ('destination contains symbolic link: ' + $root)
    }
    $prefix = $root.TrimEnd('\', '/') + '\'
    Get-ChildItem -LiteralPath $root -Recurse -Force -ErrorAction SilentlyContinue |
        Where-Object { $_.Attributes -band [IO.FileAttributes]::ReparsePoint } |
        ForEach-Object {
            $rel = $_.FullName
            if ($rel.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase)) {
                $rel = $rel.Substring($prefix.Length)
            }
            $rel -replace '\\', '/'
        }
}
[void](New-Item -ItemType Directory -Force -Path $root)
`
		res, err = m.Runner.RunPowerShell(opts.Node, script)
	} else {
		script := "root=" + m.remoteDirectory(false) + `
if [ -L "$root" ]; then
    echo "destination contains symbolic link: $root" >&2
    exit 1
fi
if [ -d "$root" ]; then
    find "$root" -type l 2>/dev/null | sed "s|^$root/||"
fi
mkdir -p "$root"
`
		res, err = m.Runner.RunSSH(opts.Node, script)
	}
	if err != nil {
		return err
	}
	if res.Stdout == "" {
		return nil
	}
	symlinks := make(map[string]struct{})
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			symlinks[line] = struct{}{}
		}
	}
	for _, f := range files {
		p := f.RelPath
		for p != "" && p != "." {
			if _, ok := symlinks[p]; ok {
				return fmt.Errorf("destination contains symbolic link: %s", p)
			}
			idx := strings.LastIndexByte(p, '/')
			if idx < 0 {
				break
			}
			p = p[:idx]
		}
	}
	return nil
}

func (m *FileManager) transfer(opts SyncOptions, env *runner.NodeEnv, files []FileInfo) error {
	if opts.Direction == "push" {
		fmt.Fprintf(os.Stderr, "Preparing remote destination...\n")
		if err := m.prepareRemoteDestination(opts, env, files); err != nil {
			return err
		}
	} else if err := validateDestination(m.WS.RepoRoot, files); err != nil {
		return err
	}
	list, err := os.CreateTemp("", "am-file-list-*")
	if err != nil {
		return err
	}
	defer os.Remove(list.Name())
	for _, f := range files {
		if _, err = list.WriteString("./" + f.RelPath + "\x00"); err != nil {
			list.Close()
			return err
		}
	}
	if err := list.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Starting %s transfer...\n", opts.Proto)
	if opts.Proto == "tar" {
		return m.transferTar(opts, env, files, list.Name())
	}
	var remoteRoot string
	if env.IsWindows {
		remoteRoot = "/cygdrive/c/Works/" + m.WS.RelPath
	} else {
		result, err := m.Runner.RunSSH(opts.Node, "printf '%s' "+m.remoteDirectory(false))
		if err != nil {
			return err
		}
		remoteRoot = result.Stdout
	}
	if strings.ContainsAny(remoteRoot, "\r\n\x00") || !strings.HasPrefix(remoteRoot, "/") {
		return fmt.Errorf("invalid remote workspace path %q", remoteRoot)
	}
	args := []string{"-az", "--progress", "--from0", "--files-from=" + list.Name()}
	if opts.FollowSymlinks {
		args = append(args, "--copy-links")
	}
	remote := opts.Node + ":" + shellQuote(remoteRoot+"/")
	if opts.Direction == "push" {
		args = append(args, "./", remote)
	} else {
		args = append(args, remote, "./")
	}
	if m.Runner.Verbose {
		fmt.Fprintf(os.Stderr, "➜ [rsync] %s\n", strings.Join(args, " "))
	}
	cmd := exec.Command("rsync", args...)
	cmd.Dir = m.WS.RepoRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (m *FileManager) sshCommand(node, command string) *exec.Cmd {
	args := []string{}
	if m.Runner.ConnectTimeout > 0 {
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", m.Runner.ConnectTimeout), "-o", "BatchMode=yes")
	}
	if m.Runner.ControlPath != "" {
		args = append(args, "-S", m.Runner.ControlPath)
	}
	args = append(args, node, command)
	return exec.Command("ssh", args...)
}

// pipeTransfer checks both process exit statuses; producer failures cannot be
// hidden by a successful tar extraction on the other end.
func pipeTransfer(producer, consumer *exec.Cmd) error {
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer read.Close()
	defer write.Close()
	producer.Stdout = write
	consumer.Stdin = read
	producer.Stderr = os.Stderr
	consumer.Stderr = os.Stderr
	if err := consumer.Start(); err != nil {
		return err
	}
	if err := producer.Start(); err != nil {
		write.Close()
		consumer.Wait()
		return err
	}
	read.Close()
	write.Close()
	producerErr := producer.Wait()
	consumerErr := consumer.Wait()
	if producerErr != nil {
		return fmt.Errorf("tar source failed: %w", producerErr)
	}
	if consumerErr != nil {
		return fmt.Errorf("tar destination failed: %w", consumerErr)
	}
	return nil
}

func (m *FileManager) transferTar(opts SyncOptions, env *runner.NodeEnv, files []FileInfo, list string) error {
	var remote string
	if env.IsWindows {
		// Start-Process inherits the native SSH handles; routing binary tar data
		// through a PowerShell pipeline would corrupt it on Windows PowerShell 5.
		var arguments []string
		if opts.Direction == "push" {
			arguments = []string{"-xf", "-", "-C", "C:/Works/" + m.WS.RelPath}
		} else {
			arguments = []string{"-cf", "-"}
			if opts.FollowSymlinks {
				arguments = append(arguments, "-h")
			}
			for _, f := range files {
				arguments = append(arguments, "./"+f.RelPath)
			}
		}
		var quoted []string
		for _, a := range arguments {
			// Start-Process joins ArgumentList. Preserve spaces using native quotes.
			quoted = append(quoted, psQuote(`"`+a+`"`))
		}
		script := "$ErrorActionPreference = 'Stop'\nSet-Location -LiteralPath " + m.remoteDirectory(true) + "\n"
		script += "$p = Start-Process -FilePath tar -ArgumentList @(" + strings.Join(quoted, ",") + ") -NoNewWindow -Wait -PassThru\nexit $p.ExitCode"
		remote = "powershell -NoProfile -EncodedCommand " + runner.EncodePowerShell(script)
	} else {
		remote = "cd " + m.remoteDirectory(false) + " && tar "
		if opts.Direction == "push" {
			remote += "-xf -"
		} else {
			remote += "-cf - "
			if opts.FollowSymlinks {
				remote += "-h "
			}
			for _, f := range files {
				remote += shellQuote("./"+f.RelPath) + " "
			}
		}
	}
	ssh := m.sshCommand(opts.Node, remote)
	ssh.Dir = m.WS.RepoRoot
	if opts.Direction == "push" {
		args := []string{"-cf", "-", "--null", "-T", list}
		if opts.FollowSymlinks {
			args = append([]string{"-h"}, args...)
		}
		pack := exec.Command("tar", args...)
		pack.Dir = m.WS.RepoRoot
		return pipeTransfer(pack, ssh)
	}
	unpack := exec.Command("tar", "-xf", "-", "-C", m.WS.RepoRoot)
	return pipeTransfer(ssh, unpack)
}
