package actions

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Action represents a single runnable button/command discovered in the workspace.
type Action struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Command        string `json:"command"`
	Source         string `json:"source"`
	Cwd            string `json:"cwd,omitempty"`
	Color          string `json:"color,omitempty"`
	SingleInstance bool   `json:"single_instance,omitempty"`
}

// Scan discovers runnable actions in dir, prioritizing .vscode/settings.json
// actionButtons first and deduplicating identical commands from other sources.
func Scan(dir string) ([]Action, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}

	var result []Action
	seenCmd := make(map[string]bool)

	add := func(a Action) {
		norm := normalizeCmd(a.Command)
		if norm == "" || seenCmd[norm] {
			return
		}
		seenCmd[norm] = true
		if a.Cwd == "" {
			a.Cwd = absDir
		}
		a.ID = fmt.Sprintf("%s:%d", strings.ToLower(strings.ReplaceAll(a.Source, " ", "-")), len(result)+1)
		result = append(result, a)
	}

	// 1. VS Code actionButtons (.vscode/settings.json) always comes first.
	for _, a := range scanVSCodeActionButtons(absDir) {
		add(a)
	}

	// 2. Makefile / GNUmakefile
	for _, a := range scanMakefile(absDir) {
		add(a)
	}

	// 3. package.json (npm / pnpm / yarn / bun)
	for _, a := range scanPackageJSON(absDir) {
		add(a)
	}

	// 4. Cargo.toml (Rust + bin/examples)
	for _, a := range scanCargo(absDir) {
		add(a)
	}

	// 5. Go module (go.mod / main.go / cmd/*)
	for _, a := range scanGo(absDir) {
		add(a)
	}

	// 6. Additional common lightweight project runners
	for _, a := range scanJustfile(absDir) {
		add(a)
	}
	for _, a := range scanPython(absDir) {
		add(a)
	}
	for _, a := range scanDockerCompose(absDir) {
		add(a)
	}

	return result, nil
}

func normalizeCmd(cmd string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(cmd)), " ")
}

type vsCodeSettings struct {
	ActionButtons *struct {
		Commands []struct {
			Name           string `json:"name"`
			Command        string `json:"command"`
			Color          string `json:"color"`
			Cwd            string `json:"cwd"`
			SingleInstance bool   `json:"singleInstance"`
		} `json:"commands"`
	} `json:"actionButtons"`
}

var vsCodeIconRe = regexp.MustCompile(`\$\([^)]+\)\s*`)

func cleanVSCodeName(name string) string {
	cleaned := strings.TrimSpace(vsCodeIconRe.ReplaceAllString(name, ""))
	if cleaned == "" {
		return strings.TrimSpace(name)
	}
	return cleaned
}

func scanVSCodeActionButtons(dir string) []Action {
	path := filepath.Join(dir, ".vscode", "settings.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	stripped := stripJSONC(data)
	var cfg vsCodeSettings
	if err := json.Unmarshal(stripped, &cfg); err != nil || cfg.ActionButtons == nil {
		return nil
	}

	var out []Action
	for _, c := range cfg.ActionButtons.Commands {
		cmd := strings.TrimSpace(c.Command)
		if cmd == "" {
			continue
		}
		name := cleanVSCodeName(c.Name)
		if name == "" {
			name = cmd
		}
		cwd := dir
		if c.Cwd != "" {
			if filepath.IsAbs(c.Cwd) {
				cwd = c.Cwd
			} else {
				cwd = filepath.Join(dir, c.Cwd)
			}
		}
		out = append(out, Action{
			Name:           name,
			Command:        cmd,
			Source:         "VS Code",
			Cwd:            cwd,
			Color:          c.Color,
			SingleInstance: c.SingleInstance,
		})
	}
	return out
}

// stripJSONC removes // line comments, /* block comments */, and trailing commas
// outside of quoted strings so standard encoding/json can parse VS Code settings.
func stripJSONC(in []byte) []byte {
	var out []byte
	inStr := false
	escaped := false
	n := len(in)

	for i := 0; i < n; i++ {
		ch := in[i]
		if inStr {
			out = append(out, ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}

		if ch == '"' {
			inStr = true
			out = append(out, ch)
			continue
		}

		if ch == '/' && i+1 < n {
			if in[i+1] == '/' {
				i += 2
				for i < n && in[i] != '\n' {
					i++
				}
				if i < n {
					out = append(out, '\n')
				}
				continue
			}
			if in[i+1] == '*' {
				i += 2
				for i+1 < n && !(in[i] == '*' && in[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}

		out = append(out, ch)
	}

	// Second pass: remove trailing commas before '}' or ']'.
	var final []byte
	inStr = false
	escaped = false
	for i := 0; i < len(out); i++ {
		ch := out[i]
		if inStr {
			final = append(final, ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			final = append(final, ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\r' || out[j] == '\n') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		final = append(final, ch)
	}
	return final
}

var makeTargetRe = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*)\s*:([^=]|$)`)

func scanMakefile(dir string) []Action {
	candidates := []string{"Makefile", "makefile", "GNUmakefile"}
	var path string
	for _, c := range candidates {
		p := filepath.Join(dir, c)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			path = p
			break
		}
	}
	if path == "" {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []Action
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") {
			continue
		}
		m := makeTargetRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		target := m[1]
		if strings.HasPrefix(target, ".") || seen[target] {
			continue
		}
		seen[target] = true
		out = append(out, Action{
			Name:    target,
			Command: "make " + target,
			Source:  "Make",
		})
	}
	return out
}

func detectNodePackageManager(dir string) string {
	switch {
	case fileExists(filepath.Join(dir, "pnpm-lock.yaml")):
		return "pnpm"
	case fileExists(filepath.Join(dir, "yarn.lock")):
		return "yarn"
	case fileExists(filepath.Join(dir, "bun.lockb")) || fileExists(filepath.Join(dir, "bun.lock")):
		return "bun"
	default:
		return "npm"
	}
}

func scanPackageJSON(dir string) []Action {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil || len(pkg.Scripts) == 0 {
		return nil
	}

	pm := detectNodePackageManager(dir)
	names := make([]string, 0, len(pkg.Scripts))
	for k := range pkg.Scripts {
		names = append(names, k)
	}
	sort.Strings(names)

	out := make([]Action, 0, len(names))
	for _, name := range names {
		out = append(out, Action{
			Name:    name,
			Command: fmt.Sprintf("%s run %s", pm, name),
			Source:  strings.ToUpper(pm),
		})
	}
	return out
}

var cargoNameRe = regexp.MustCompile(`^\s*name\s*=\s*"([^"]+)"`)

func scanCargo(dir string) []Action {
	cargoPath := filepath.Join(dir, "Cargo.toml")
	data, err := os.ReadFile(cargoPath)
	if err != nil {
		return nil
	}

	out := []Action{
		{Name: "check", Command: "cargo check", Source: "Cargo"},
		{Name: "build", Command: "cargo build", Source: "Cargo"},
		{Name: "test", Command: "cargo test", Source: "Cargo"},
		{Name: "run", Command: "cargo run", Source: "Cargo"},
	}

	seenBin := make(map[string]bool)
	seenEx := make(map[string]bool)

	section := ""
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		if m := cargoNameRe.FindStringSubmatch(line); m != nil {
			name := m[1]
			switch section {
			case "[[bin]]":
				if !seenBin[name] {
					seenBin[name] = true
					out = append(out, Action{
						Name:    "bin: " + name,
						Command: "cargo run --bin " + name,
						Source:  "Cargo",
					})
				}
			case "[[example]]":
				if !seenEx[name] {
					seenEx[name] = true
					out = append(out, Action{
						Name:    "example: " + name,
						Command: "cargo run --example " + name,
						Source:  "Cargo",
					})
				}
			}
		}
	}

	// Also discover implicit bins under src/bin/*.rs and examples under examples/*.rs
	if entries, err := os.ReadDir(filepath.Join(dir, "src", "bin")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rs") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".rs")
			if !seenBin[name] {
				seenBin[name] = true
				out = append(out, Action{
					Name:    "bin: " + name,
					Command: "cargo run --bin " + name,
					Source:  "Cargo",
				})
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "examples")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".rs") {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".rs")
			if !seenEx[name] {
				seenEx[name] = true
				out = append(out, Action{
					Name:    "example: " + name,
					Command: "cargo run --example " + name,
					Source:  "Cargo",
				})
			}
		}
	}

	return out
}

func scanGo(dir string) []Action {
	hasGoMod := fileExists(filepath.Join(dir, "go.mod"))
	hasMainGo := fileExists(filepath.Join(dir, "main.go"))
	if !hasGoMod && !hasMainGo {
		return nil
	}

	var out []Action
	if hasMainGo {
		out = append(out, Action{Name: "run .", Command: "go run .", Source: "Go"})
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "cmd")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			cmdDir := filepath.Join(dir, "cmd", e.Name())
			if hasGoFiles(cmdDir) {
				pkg := "./cmd/" + e.Name()
				out = append(out,
					Action{Name: "run " + e.Name(), Command: "go run " + pkg, Source: "Go"},
					Action{Name: "build " + e.Name(), Command: "go build " + pkg, Source: "Go"},
				)
			}
		}
	}
	out = append(out,
		Action{Name: "test ./...", Command: "go test ./...", Source: "Go"},
		Action{Name: "build ./...", Command: "go build ./...", Source: "Go"},
		Action{Name: "vet ./...", Command: "go vet ./...", Source: "Go"},
	)
	return out
}

var justRecipeRe = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_-]*)(?:\s+[^:]*)?:`)

func scanJustfile(dir string) []Action {
	var path string
	for _, name := range []string{"justfile", "Justfile"} {
		p := filepath.Join(dir, name)
		if fileExists(p) {
			path = p
			break
		}
	}
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []Action
	seen := make(map[string]bool)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "@") {
			continue
		}
		if strings.Contains(line, ":=") {
			continue
		}
		if m := justRecipeRe.FindStringSubmatch(line); m != nil {
			recipe := m[1]
			if strings.HasPrefix(recipe, "_") || seen[recipe] {
				continue
			}
			seen[recipe] = true
			out = append(out, Action{
				Name:    recipe,
				Command: "just " + recipe,
				Source:  "Just",
			})
		}
	}
	return out
}

func scanPython(dir string) []Action {
	hasPyProject := fileExists(filepath.Join(dir, "pyproject.toml"))
	hasRequirements := fileExists(filepath.Join(dir, "requirements.txt"))
	if !hasPyProject && !hasRequirements {
		return nil
	}

	var out []Action
	if fileExists(filepath.Join(dir, "uv.lock")) {
		out = append(out,
			Action{Name: "uv sync", Command: "uv sync", Source: "Python"},
			Action{Name: "uv pytest", Command: "uv run pytest", Source: "Python"},
		)
	} else {
		out = append(out, Action{Name: "pytest", Command: "pytest", Source: "Python"})
	}
	if fileExists(filepath.Join(dir, "main.py")) {
		cmd := "python3 main.py"
		if fileExists(filepath.Join(dir, "uv.lock")) {
			cmd = "uv run python main.py"
		}
		out = append(out, Action{Name: "run main.py", Command: cmd, Source: "Python"})
	}
	return out
}

func scanDockerCompose(dir string) []Action {
	for _, name := range []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"} {
		if fileExists(filepath.Join(dir, name)) {
			return []Action{
				{Name: "up -d", Command: "docker compose up -d", Source: "Docker"},
				{Name: "logs -f", Command: "docker compose logs -f", Source: "Docker", SingleInstance: true},
				{Name: "down", Command: "docker compose down", Source: "Docker"},
			}
		}
	}
	return nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func hasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") {
			return true
		}
	}
	return false
}
