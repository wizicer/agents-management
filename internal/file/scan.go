package file

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agents_management/internal/runner"
)

type scanEntry struct {
	Kind      string
	RelPath   string
	SizeBytes int64
	Detail    string
}

// Inventory errors are retained as entries so unrelated paths do not block a transfer.
func scanLocal(root string, follow bool, roots ...string) ([]scanEntry, error) {
	var entries []scanEntry
	ancestors := map[string]bool{}
	var walk func(string, string)
	walk = func(diskPath, rel string) {
		if metadataPath(rel) {
			return
		}
		info, err := os.Lstat(diskPath)
		fail := func(err error) { entries = append(entries, scanEntry{Kind: "E", RelPath: rel, Detail: err.Error()}) }
		if err != nil {
			fail(err)
			return
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if !follow {
				entries = append(entries, scanEntry{Kind: "L", RelPath: rel})
				return
			}
			info, err = os.Stat(diskPath)
			if err != nil {
				fail(err)
				return
			}
		}
		if info.IsDir() {
			physical, err := filepath.EvalSymlinks(diskPath)
			if err != nil {
				fail(err)
				return
			}
			if ancestors[physical] {
				fail(fmt.Errorf("symbolic link cycle"))
				return
			}
			ancestors[physical] = true
			defer delete(ancestors, physical)
			children, err := os.ReadDir(diskPath)
			if err != nil {
				fail(err)
				return
			}
			entries = append(entries, scanEntry{Kind: "D", RelPath: rel})
			for _, child := range children {
				childRel := child.Name()
				if rel != "." {
					childRel = rel + "/" + childRel
				}
				walk(filepath.Join(diskPath, child.Name()), childRel)
			}
		} else if info.Mode().IsRegular() {
			entries = append(entries, scanEntry{Kind: "F", RelPath: rel, SizeBytes: info.Size()})
		}
	}
	if len(roots) == 0 {
		roots = []string{"."}
	}
	for _, rel := range roots {
		skipped := false
		if !follow {
			for parent := filepath.Dir(filepath.FromSlash(rel)); parent != "."; parent = filepath.Dir(parent) {
				info, err := os.Lstat(filepath.Join(root, parent))
				if err == nil && info.Mode()&os.ModeSymlink != 0 {
					entries = append(entries, scanEntry{Kind: "L", RelPath: filepath.ToSlash(parent)})
					skipped = true
					break
				}
			}
		}
		if !skipped {
			walk(filepath.Join(root, filepath.FromSlash(rel)), rel)
		}
	}
	return entries, nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
func psQuote(s string) string    { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// remoteDirectory is a shell expression, never an unquoted user path.
func (m *FileManager) remoteDirectory(windows bool) string {
	if windows {
		return psQuote("C:/Works/" + m.WS.RelPath)
	}
	return `"${AM_WORKS_ROOT:-$HOME/Works}"/` + shellQuote(m.WS.RelPath)
}

func (m *FileManager) scanRemote(opts SyncOptions, env *runner.NodeEnv) ([]scanEntry, error) {
	patterns, err := m.normalizeTargetPaths(opts.Paths)
	if err != nil {
		return nil, err
	}
	roots := scanRoots(patterns)
	var result *runner.Result
	if env.IsWindows {
		result, err = m.Runner.RunPowerShell(opts.Node, m.windowsScanScript(opts.FollowSymlinks, roots...))
	} else {
		result, err = m.Runner.RunSSH(opts.Node, "sh -c "+shellQuote(m.posixScanScript(opts.FollowSymlinks, roots...)))
	}
	if err != nil {
		return nil, parseScanError(err, result.Stderr, opts.Node, m.WS.RelPath)
	}
	return parseInventory(result.Stdout)
}

// NUL records preserve spaces, quotes, and Unicode without shell-dependent globbing.
func parseInventory(raw string) ([]scanEntry, error) {
	if raw == "" {
		return nil, nil
	}
	fields := strings.Split(raw, "\x00")
	if fields[len(fields)-1] != "" || (len(fields)-1)%3 != 0 {
		return nil, fmt.Errorf("invalid remote inventory")
	}
	var entries []scanEntry
	for i := 0; i < len(fields)-1; i += 3 {
		kind, value, rel := fields[i], fields[i+1], fields[i+2]
		rel = strings.TrimPrefix(rel, "./")
		if !safeRelative(rel) {
			return nil, fmt.Errorf("unsafe remote inventory path %q", rel)
		}
		e := scanEntry{Kind: kind, RelPath: rel, Detail: value}
		switch kind {
		case "F":
			size, err := strconv.ParseInt(value, 10, 64)
			if err != nil || size < 0 {
				return nil, fmt.Errorf("invalid remote file size for %q", rel)
			}
			e.SizeBytes = size
		case "D", "L", "E":
		default:
			return nil, fmt.Errorf("invalid remote inventory entry %q", kind)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func (m *FileManager) posixScanScript(follow bool, roots ...string) string {
	if len(roots) == 0 {
		roots = []string{"."}
	}
	var quoted []string
	for _, root := range roots {
		quoted = append(quoted, shellQuote(root))
	}
	return fmt.Sprintf(`d=%s
if [ ! -d "$d" ]; then
    echo "AM_WS_NOT_FOUND:$d" >&2
    exit 3
fi
cd "$d" || exit 3
follow=%t
emit() { printf '%%s\000%%s\000%%s\000' "$1" "$2" "$3"; }
walk() (
    p=$1
    case "$p" in .[gG][iI][tT]|*/.[gG][iI][tT]) exit 0 ;; esac
    if [ -L "$p" ] && [ "$follow" = false ]; then
        emit L 0 "$p"
    elif [ -d "$p" ]; then
        if [ ! -r "$p" ] || [ ! -x "$p" ]; then
            emit E 'cannot read directory' "$p"
            exit
        fi
        physical=$(cd "$p" && pwd -P) || { emit E 'cannot resolve directory' "$p"; exit; }
        case "$ancestors" in *"|$physical|"*) emit E 'symbolic link cycle' "$p"; exit ;; esac
        ancestors="$ancestors|$physical|"
        emit D 0 "$p"
        for child in "$p"/* "$p"/.[!.]* "$p"/..?*; do
            [ -e "$child" ] || [ -L "$child" ] || continue
            walk "$child"
        done
    elif [ -f "$p" ]; then
        size=$(wc -c < "$p") || { emit E 'cannot read file' "$p"; exit; }
        emit F "$(printf '%%s' "$size" | tr -d '[:space:]')" "$p"
    elif [ -L "$p" ]; then
        emit E 'broken or cyclic symbolic link' "$p"
    fi
)
ancestors=
for root in %s; do
    skipped=false
    if [ "$follow" = false ]; then
        parent=$(dirname "$root")
        while [ "$parent" != . ]; do
            if [ -L "$parent" ]; then
                emit L 0 "$parent"
                skipped=true
                break
            fi
            parent=$(dirname "$parent")
        done
    fi
    if [ "$skipped" = false ]; then
        if [ "$root" = . ]; then walk .; else walk "./$root"; fi
    fi
done
`, m.remoteDirectory(false), follow, strings.Join(quoted, " "))
}

func (m *FileManager) windowsScanScript(follow bool, roots ...string) string {
	if len(roots) == 0 {
		roots = []string{"."}
	}
	var quoted []string
	for _, root := range roots {
		quoted = append(quoted, psQuote(root))
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$root = %s
if (-not (Test-Path -LiteralPath $root -PathType Container)) {
    [Console]::Error.WriteLine('AM_WS_NOT_FOUND:' + $root)
    exit 3
}
$follow = $%t
function Emit($kind, $value, $rel) {
    [Console]::Write("$kind" + [char]0 + "$value" + [char]0 + "$rel" + [char]0)
}
function Walk($disk, $rel, $ancestors) {
    if (($rel -split '/') -contains '.git') { return }
    try {
        $item = Get-Item -LiteralPath $disk -Force
        $physical = $item.FullName
        $links = @{}
        while ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
            if (-not $follow) { Emit 'L' '0' $rel; return }
            if ($links.ContainsKey($physical)) { throw 'symbolic link cycle' }
            $links[$physical] = $true
            $target = @($item.Target)[0]
            if (-not $target) { throw 'cannot resolve reparse point' }
            if (-not [IO.Path]::IsPathRooted($target)) {
                $target = Join-Path (Split-Path -Parent $physical) $target
            }
            $item = Get-Item -LiteralPath $target -Force
            $physical = $item.FullName
        }
        if ($item.PSIsContainer) {
            if ($ancestors -contains $physical) { throw 'symbolic link cycle' }
            Emit 'D' '0' $rel
            foreach ($child in Get-ChildItem -LiteralPath $physical -Force) {
                $childRel = if ($rel -eq '.') { $child.Name } else { $rel + '/' + $child.Name }
                Walk $child.FullName $childRel (@($ancestors) + @($physical))
            }
        } elseif ($item -is [IO.FileInfo]) {
            Emit 'F' $item.Length $rel
        }
    } catch {
        Emit 'E' $_.Exception.Message $rel
    }
}
foreach ($rel in @(%s)) {
    $skipped = $false
    if (-not $follow) {
        $parent = Split-Path -Parent $rel
        while ($parent -and $parent -ne '.') {
            $item = Get-Item -LiteralPath (Join-Path $root $parent) -Force -ErrorAction SilentlyContinue
            if ($item -and ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                Emit 'L' '0' ($parent.Replace('\', '/'))
                $skipped = $true
                break
            }
            $parent = Split-Path -Parent $parent
        }
    }
    if (-not $skipped) { Walk (Join-Path $root $rel) $rel @() }
}
`, m.remoteDirectory(true), follow, strings.Join(quoted, ","))
}

// parseScanError extracts structured remote scan errors and formats actionable guidance.
func parseScanError(err error, stderr, node, remoteWorkDir string) error {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "AM_WS_NOT_FOUND:") {
			wsPath := strings.TrimPrefix(line, "AM_WS_NOT_FOUND:")
			return fmt.Errorf("remote workspace does not exist at %s on %s", wsPath, node)
		}
		if strings.HasPrefix(line, "AM_NOT_FOUND:") {
			notFoundPath := strings.TrimPrefix(line, "AM_NOT_FOUND:")
			return fmt.Errorf("remote path not found: %q on %s (at %s/%s)", notFoundPath, node, remoteWorkDir, notFoundPath)
		}
	}

	cleanErr := strings.TrimSpace(stderr)
	if cleanErr == "" {
		cleanErr = err.Error()
	} else if idx := strings.Index(cleanErr, "\n"); idx > 0 {
		cleanErr = strings.TrimSpace(cleanErr[:idx])
	}
	return fmt.Errorf("failed to scan remote path on %s: %s", node, cleanErr)
}
