package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// IsAvailable reports whether the `hc` binary is present in PATH.
func IsAvailable() bool {
	_, err := exec.LookPath("hc")
	return err == nil
}

// CmdRunner executes external commands (abstracted for unit testing).
type CmdRunner interface {
	Run(ctx context.Context, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

// EnvRunner is an optional CmdRunner extension that accepts an explicit environment slice.
type EnvRunner interface {
	RunWithEnv(ctx context.Context, env []string, name string, args ...string) (stdout []byte, stderr []byte, err error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	return (execRunner{}).RunWithEnv(ctx, nil, name, args...)
}

func (execRunner) RunWithEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), err
}

func filterEnv(environ []string, unsetKeys ...string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		skip := false
		for _, k := range unsetKeys {
			if strings.HasPrefix(entry, k+"=") {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, entry)
		}
	}
	return out
}

// Client wraps `hc` and `herdr-app` invocations.
type Client struct {
	Runner         CmdRunner
	SelfTerminalID string
	Verbose        bool
	Quiet          bool
	Out            io.Writer
	ErrOut         io.Writer
	Sleep          func(ctx context.Context, d time.Duration) error
	Now            func() time.Time
}

// NewClient constructs a Client with default OS runner, environment, and stdio.
func NewClient(verbose, quiet bool) *Client {
	return &Client{
		Runner:         execRunner{},
		SelfTerminalID: strings.TrimSpace(os.Getenv("HC_TERMINAL_ID")),
		Verbose:        verbose,
		Quiet:          quiet,
		Out:            os.Stdout,
		ErrOut:         os.Stderr,
		Sleep:          sleepWithContext,
		Now:            time.Now,
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// AppList mirrors the JSON output of `herdr-app ls`.
type AppList struct {
	Spaces []AppSpace `json:"spaces"`
}

// AppSpace represents a space in `herdr-app ls`.
type AppSpace struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Folder  string   `json:"folder"`
	Machine *string  `json:"machine"`
	Active  bool     `json:"active"`
	Tabs    []AppTab `json:"tabs"`
}

// AppTab represents a tab in `herdr-app ls`.
type AppTab struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Active    bool          `json:"active"`
	Settled   bool          `json:"settled"`
	Terminals []AppTerminal `json:"terminals"`
}

// AppTerminal represents a panel/terminal entry in `herdr-app ls`.
type AppTerminal struct {
	Terminal  string `json:"terminal"`
	Pane      string `json:"pane"`
	Status    string `json:"status"`
	App       string `json:"app"`
	Name      string `json:"name"`
	SubAgents []any  `json:"sub_agents"`
}

// ResolvedTarget holds the resolved terminal address and optional `herdr-app ls` metadata.
type ResolvedTarget struct {
	Terminal string
	Pane     string
	Space    string
	Tab      string
	App      string
	Status   string
}

var paneIDPattern = regexp.MustCompile(`^([a-zA-Z0-9._-]+/)?p[0-9a-f]{8,}$`)

func looksLikePaneID(s string) bool {
	return paneIDPattern.MatchString(strings.TrimSpace(s))
}

func hasAgent(t AppTerminal) bool {
	return strings.TrimSpace(t.App) != "" ||
		strings.TrimSpace(t.Status) != "" ||
		len(t.SubAgents) > 0
}

func (c *Client) runCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	return c.runCmdEnv(ctx, nil, name, args...)
}

func (c *Client) runCmdEnv(ctx context.Context, unsetEnv []string, name string, args ...string) ([]byte, error) {
	if c.Verbose {
		fmt.Fprintf(c.ErrOut, "▶ %s %s\n", name, strings.Join(args, " "))
	}
	var stdout, stderr []byte
	var err error
	if len(unsetEnv) > 0 {
		if er, ok := c.Runner.(EnvRunner); ok {
			env := filterEnv(os.Environ(), unsetEnv...)
			stdout, stderr, err = er.RunWithEnv(ctx, env, name, args...)
		} else {
			stdout, stderr, err = c.Runner.Run(ctx, name, args...)
		}
	} else {
		stdout, stderr, err = c.Runner.Run(ctx, name, args...)
	}
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = strings.TrimSpace(string(stdout))
		}
		if msg != "" {
			return stdout, fmt.Errorf("%s %s failed: %w (%s)", name, strings.Join(args, " "), err, msg)
		}
		return stdout, fmt.Errorf("%s %s failed: %w", name, strings.Join(args, " "), err)
	}
	return stdout, nil
}

func (c *Client) listApp(ctx context.Context) (*AppList, error) {
	out, err := c.runCmd(ctx, "herdr-app", "ls")
	if err != nil {
		return nil, err
	}
	var list AppList
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("failed to parse 'herdr-app ls' JSON: %w", err)
	}
	return &list, nil
}

// ResolveTarget resolves a target string (`""`, `p`, `partner`, pane ID, or terminal ID/name)
// into a concrete terminal address for `hc`.
func (c *Client) ResolveTarget(ctx context.Context, target string) (*ResolvedTarget, error) {
	t := strings.TrimSpace(target)
	lower := strings.ToLower(t)

	if t == "" || lower == "p" || lower == "partner" {
		return c.resolvePartner(ctx)
	}

	if looksLikePaneID(t) {
		list, err := c.listApp(ctx)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve pane %q via herdr-app ls: %w", t, err)
		}
		for _, sp := range list.Spaces {
			for _, tb := range sp.Tabs {
				for _, term := range tb.Terminals {
					if term.Pane == t {
						return &ResolvedTarget{
							Terminal: term.Terminal,
							Pane:     term.Pane,
							Space:    sp.Name,
							Tab:      tb.Name,
							App:      term.App,
							Status:   term.Status,
						}, nil
					}
				}
			}
		}
		return nil, fmt.Errorf("pane %q not found in herdr-app ls", t)
	}

	return &ResolvedTarget{Terminal: t}, nil
}

func (c *Client) resolvePartner(ctx context.Context) (*ResolvedTarget, error) {
	self := strings.TrimSpace(c.SelfTerminalID)
	if self == "" {
		return nil, fmt.Errorf("HC_TERMINAL_ID is not set; cannot resolve partner panel (pass a target terminal or pane ID explicitly)")
	}

	list, err := c.listApp(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query partner panel via herdr-app ls: %w", err)
	}

	for _, sp := range list.Spaces {
		for _, tb := range sp.Tabs {
			foundSelf := false
			var others []AppTerminal
			for _, term := range tb.Terminals {
				if term.Terminal == self {
					foundSelf = true
				} else {
					others = append(others, term)
				}
			}
			if !foundSelf {
				continue
			}
			if len(others) == 0 {
				return nil, fmt.Errorf("no partner panel found in the same tab as %s (%s / %s)", self, sp.Name, tb.Name)
			}

			chosen := others[0]
			for _, cand := range others {
				if hasAgent(cand) {
					chosen = cand
					break
				}
			}
			return &ResolvedTarget{
				Terminal: chosen.Terminal,
				Pane:     chosen.Pane,
				Space:    sp.Name,
				Tab:      tb.Name,
				App:      chosen.App,
				Status:   chosen.Status,
			}, nil
		}
	}

	return nil, fmt.Errorf("current terminal %q not found in herdr-app ls", self)
}

func (c *Client) enrichTarget(ctx context.Context, res *ResolvedTarget) {
	if res == nil || res.Pane != "" {
		return
	}
	list, err := c.listApp(ctx)
	if err != nil {
		return
	}
	for _, sp := range list.Spaces {
		for _, tb := range sp.Tabs {
			for _, term := range tb.Terminals {
				if term.Terminal == res.Terminal {
					res.Pane = term.Pane
					res.Space = sp.Name
					res.Tab = tb.Name
					res.App = term.App
					res.Status = term.Status
					return
				}
			}
		}
	}
}

// TerminalInfo mirrors the relevant fields returned by `hc get --json`.
type TerminalInfo struct {
	Address    string            `json:"address"`
	Argv       []string          `json:"argv"`
	Cols       int               `json:"cols"`
	Rows       int               `json:"rows"`
	Cwd        string            `json:"cwd"`
	State      string            `json:"state"`
	Name       *string           `json:"name"`
	Title      string            `json:"title"`
	Turn       int               `json:"turn"`
	Identity   string            `json:"identity"`
	Keep       bool              `json:"keep"`
	Labels     map[string]string `json:"labels"`
	Foreground *ForegroundInfo   `json:"foreground"`
	Status     *StatusInfo       `json:"status"`
}

// ForegroundInfo represents the foreground process in `hc get --json`.
type ForegroundInfo struct {
	Name string   `json:"name"`
	PID  int      `json:"pid"`
	Cwd  string   `json:"cwd"`
	Argv []string `json:"argv"`
}

// StatusInfo represents the agent status in `hc get --json`.
type StatusInfo struct {
	App   string `json:"app"`
	Msg   string `json:"msg"`
	State string `json:"state"`
}

// Probe inspects basic information about the target panel/terminal.
func (c *Client) Probe(ctx context.Context, target string, jsonOutput bool) error {
	resolved, err := c.ResolveTarget(ctx, target)
	if err != nil {
		return err
	}
	c.enrichTarget(ctx, resolved)

	out, err := c.runCmd(ctx, "hc", "get", "--json", resolved.Terminal)
	if err != nil {
		return err
	}

	if jsonOutput {
		var raw map[string]any
		if uErr := json.Unmarshal(out, &raw); uErr == nil {
			if resolved.Pane != "" {
				raw["pane"] = resolved.Pane
			}
			if resolved.Space != "" {
				raw["space"] = resolved.Space
			}
			if resolved.Tab != "" {
				raw["tab"] = resolved.Tab
			}
			encoded, mErr := json.MarshalIndent(raw, "", "  ")
			if mErr == nil {
				fmt.Fprintln(c.Out, string(encoded))
				return nil
			}
		}
		fmt.Fprintln(c.Out, strings.TrimSpace(string(out)))
		return nil
	}

	var info TerminalInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return fmt.Errorf("failed to parse 'hc get --json' output: %w", err)
	}

	addr := info.Address
	if addr == "" {
		addr = resolved.Terminal
	}
	fmt.Fprintf(c.Out, "Terminal:   %s", addr)
	if info.Name != nil && *info.Name != "" {
		fmt.Fprintf(c.Out, " (name: %s)", *info.Name)
	}
	fmt.Fprintln(c.Out)

	if resolved.Pane != "" {
		fmt.Fprintf(c.Out, "Pane:       %s\n", resolved.Pane)
	}
	if resolved.Space != "" || resolved.Tab != "" {
		fmt.Fprintf(c.Out, "Location:   %s / tab %s\n", resolved.Space, resolved.Tab)
	} else if where := info.Labels["where"]; where != "" {
		fmt.Fprintf(c.Out, "Location:   %s\n", where)
	}
	fmt.Fprintf(c.Out, "State:      %s (turn: %d, keep: %v)\n", info.State, info.Turn, info.Keep)
	if info.Status != nil {
		msgPart := ""
		if info.Status.Msg != "" {
			msgPart = " - " + info.Status.Msg
		}
		fmt.Fprintf(c.Out, "Agent:      %s [%s]%s\n", info.Status.App, info.Status.State, msgPart)
	} else if resolved.App != "" {
		fmt.Fprintf(c.Out, "Agent:      %s [%s]\n", resolved.App, resolved.Status)
	}
	if info.Foreground != nil {
		fmt.Fprintf(c.Out, "Foreground: %s (pid %d)", info.Foreground.Name, info.Foreground.PID)
		if len(info.Foreground.Argv) > 0 {
			fmt.Fprintf(c.Out, " [%s]", strings.Join(info.Foreground.Argv, " "))
		}
		fmt.Fprintln(c.Out)
	}
	if info.Cwd != "" {
		fmt.Fprintf(c.Out, "CWD:        %s\n", info.Cwd)
	}
	if info.Cols > 0 && info.Rows > 0 {
		fmt.Fprintf(c.Out, "Size:       %dx%d\n", info.Cols, info.Rows)
	}
	return nil
}

// ReadOptions holds flags for `am hc read`.
type ReadOptions struct {
	Target    string
	ExtraArgs []string
}

// Read prints the screen and history of the target panel via `hc read`.
func (c *Client) Read(ctx context.Context, opts ReadOptions) error {
	resolved, err := c.ResolveTarget(ctx, opts.Target)
	if err != nil {
		return err
	}

	args := make([]string, 0, 2+len(opts.ExtraArgs))
	args = append(args, "read")
	args = append(args, opts.ExtraArgs...)
	args = append(args, resolved.Terminal)

	out, err := c.runCmd(ctx, "hc", args...)
	if err != nil {
		return err
	}
	_, _ = c.Out.Write(out)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		fmt.Fprintln(c.Out)
	}
	return nil
}

// SendOptions configures `am hc send`.
type SendOptions struct {
	Target       string
	Message      string
	Count        int
	Infinite     bool
	InitialDelay time.Duration
	Interval     time.Duration
	StopOnError  bool
	ExtraArgs    []string
}

// Send dispatches a message to the target panel via `hc send`, supporting
// initial delay, repeat count or infinite loop, per-iteration interval, and stop-on-error.
// An empty message sends an Enter key press via `hc keys` (or `hc send ""` if send-specific flags are set).
func (c *Client) Send(ctx context.Context, opts SendOptions) error {
	if !opts.Infinite && opts.Count <= 0 {
		return fmt.Errorf("count must be >= 1 (or pass --loop for unlimited repeats)")
	}

	resolved, err := c.ResolveTarget(ctx, opts.Target)
	if err != nil {
		return err
	}

	subcmd, args := buildSendCommand(resolved.Terminal, opts.Message, opts.ExtraArgs)

	if opts.InitialDelay > 0 {
		if !c.Quiet {
			if opts.InitialDelay > 30*time.Minute {
				nowFn := c.Now
				if nowFn == nil {
					nowFn = time.Now
				}
				now := nowFn()
				effectiveAt := now.Add(opts.InitialDelay)
				layout := "2006-01-02 15:04:05"
				if now.Year() == effectiveAt.Year() && now.YearDay() == effectiveAt.YearDay() {
					layout = "15:04:05"
				}
				fmt.Fprintf(c.ErrOut, "⏳ Waiting %s before sending to %s (effective at %s)...\n",
					formatDisplayDuration(opts.InitialDelay), resolved.Terminal, effectiveAt.Format(layout))
			} else {
				fmt.Fprintf(c.ErrOut, "⏳ Waiting %s before sending to %s...\n", formatDisplayDuration(opts.InitialDelay), resolved.Terminal)
			}
		}
		if err := c.Sleep(ctx, opts.InitialDelay); err != nil {
			return err
		}
	}

	isLoop := opts.Infinite || opts.Count > 1
	var lastErr error

	for i := 1; opts.Infinite || i <= opts.Count; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if isLoop && !c.Quiet {
			total := "∞"
			if !opts.Infinite {
				total = fmt.Sprintf("%d", opts.Count)
			}
			fmt.Fprintf(c.ErrOut, "📤 [%d/%s] Sending to %s...\n", i, total, resolved.Terminal)
		}

		// Unset HC_TERMINAL_ID so `hc send` delivers raw text without wrapping in <hc from="...">.
		out, err := c.runCmdEnv(ctx, []string{"HC_TERMINAL_ID"}, subcmd, args...)
		if len(out) > 0 {
			_, _ = c.Out.Write(out)
			if out[len(out)-1] != '\n' {
				fmt.Fprintln(c.Out)
			}
		}

		if err != nil {
			lastErr = err
			if !isLoop || opts.StopOnError {
				return err
			}
			fmt.Fprintf(c.ErrOut, "⚠️  [%d] send failed (continuing): %v\n", i, err)
		}

		if !opts.Infinite && i >= opts.Count {
			break
		}

		if opts.Interval > 0 {
			if !c.Quiet {
				fmt.Fprintf(c.ErrOut, "⏱️  Waiting %s before next send...\n", opts.Interval)
			}
			if err := c.Sleep(ctx, opts.Interval); err != nil {
				return err
			}
		}
	}

	if isLoop && lastErr != nil && opts.StopOnError {
		return lastErr
	}
	return nil
}

func buildSendCommand(terminal, message string, extraArgs []string) (string, []string) {
	if message == "" {
		var keysArgs []string
		hasSendOnlyFlag := false
		for _, a := range extraArgs {
			if a == "--json" {
				keysArgs = append(keysArgs, a)
			} else {
				hasSendOnlyFlag = true
			}
		}
		if !hasSendOnlyFlag {
			args := make([]string, 0, 3+len(keysArgs))
			args = append(args, "keys")
			args = append(args, keysArgs...)
			args = append(args, "--", terminal, "enter")
			return "hc", args
		}
	}

	args := make([]string, 0, 4+len(extraArgs))
	args = append(args, "send")
	args = append(args, extraArgs...)
	args = append(args, "--", terminal, message)
	return "hc", args
}

// ReadMessageFile reads message content from a file path (or "-" for stdin),
// trimming trailing CR/LF so `hc send` does not append an extra blank line before Enter.
func ReadMessageFile(path string) (string, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("failed to read message file %q: %w", path, err)
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

// ParseDuration parses a Go duration string (e.g. "5s", "1m30s") or a plain number as seconds.
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d < 0 {
			return 0, fmt.Errorf("duration %q cannot be negative", raw)
		}
		return d, nil
	}
	// Fallback: allow plain integer/float seconds like "5" or "1.5"
	if d, err := time.ParseDuration(s + "s"); err == nil {
		if d < 0 {
			return 0, fmt.Errorf("duration %q cannot be negative", raw)
		}
		return d, nil
	}
	return 0, fmt.Errorf("invalid duration %q (use e.g. 5s, 1m, or seconds like 5)", raw)
}

// ParseDelay parses either a duration (via ParseDuration) or a wall-clock time
// ("HH:MM" with 1 colon or "HH:MM:SS" with 2 colons) into the duration until
// the nearest upcoming occurrence relative to now.
func ParseDelay(raw string, now time.Time) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, ":") {
		return ParseDuration(s)
	}

	parts := strings.Split(s, ":")
	if len(parts) != 2 && len(parts) != 3 {
		return 0, fmt.Errorf("invalid time %q (use HH:MM or HH:MM:SS)", raw)
	}

	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, fmt.Errorf("invalid hour in %q (must be 0-23)", raw)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("invalid minute in %q (must be 0-59)", raw)
	}
	second := 0
	if len(parts) == 3 {
		second, err = strconv.Atoi(parts[2])
		if err != nil || second < 0 || second > 59 {
			return 0, fmt.Errorf("invalid second in %q (must be 0-59)", raw)
		}
	}

	target := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, second, 0, now.Location())
	if !target.After(now) {
		target = target.AddDate(0, 0, 1)
	}
	return target.Sub(now), nil
}

func formatDisplayDuration(d time.Duration) string {
	if d < time.Second {
		return d.String()
	}
	rounded := d.Round(time.Second)
	s := rounded.String()
	if rounded >= time.Minute {
		s = strings.TrimSuffix(s, "0s")
		if rounded >= time.Hour {
			s = strings.TrimSuffix(s, "0m")
		}
	}
	return s
}

// SpaceCloseOptions configures `am hc space close`.
type SpaceCloseOptions struct {
	Yes          bool
	Timeout      time.Duration
	PollInterval time.Duration
	Confirm      func(prompt string) bool
}

type spaceTarget struct {
	AppTerminal
	Tab string
}

// SpaceClose finds all other terminals in the current space, sends Ctrl+C twice
// followed by "exit", waits for all of them to exit, and then exits the current
// terminal only if every other terminal exited cleanly.
func (c *Client) SpaceClose(ctx context.Context, opts SpaceCloseOptions) error {
	self := strings.TrimSpace(c.SelfTerminalID)
	if self == "" {
		return fmt.Errorf("HC_TERMINAL_ID is not set; cannot determine current space")
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = 300 * time.Millisecond
	}

	list, err := c.listApp(ctx)
	if err != nil {
		return fmt.Errorf("failed to list herdr spaces: %w", err)
	}

	var currentSpace *AppSpace
	for i := range list.Spaces {
		sp := &list.Spaces[i]
		for _, tb := range sp.Tabs {
			for _, term := range tb.Terminals {
				if term.Terminal == self {
					currentSpace = sp
					break
				}
			}
			if currentSpace != nil {
				break
			}
		}
		if currentSpace != nil {
			break
		}
	}
	if currentSpace == nil {
		return fmt.Errorf("current terminal %q not found in herdr-app ls", self)
	}

	var others []spaceTarget
	for _, tb := range currentSpace.Tabs {
		for _, term := range tb.Terminals {
			if term.Terminal != self {
				others = append(others, spaceTarget{AppTerminal: term, Tab: tb.Name})
			}
		}
	}

	var liveTargets []spaceTarget
	for _, t := range others {
		live, err := c.isTerminalLive(ctx, t.Terminal)
		if err != nil || live {
			liveTargets = append(liveTargets, t)
		}
	}

	if !opts.Yes {
		if len(liveTargets) == 0 {
			prompt := fmt.Sprintf("No other live terminals in space %q. Exit current terminal %s? [y/N]: ", currentSpace.Name, self)
			if !c.promptConfirm(opts.Confirm, prompt) {
				return fmt.Errorf("space close aborted")
			}
		} else {
			fmt.Fprintf(c.ErrOut, "⚠️  Space %q has %d other live terminal(s) to close:\n", currentSpace.Name, len(liveTargets))
			for _, t := range liveTargets {
				extra := ""
				if t.App != "" {
					extra = fmt.Sprintf(" (%s", t.App)
					if t.Status != "" {
						extra += " [" + t.Status + "]"
					}
					extra += ")"
				}
				fmt.Fprintf(c.ErrOut, "   • %s [tab %s]%s\n", t.Terminal, t.Tab, extra)
			}
			prompt := fmt.Sprintf("Send Ctrl+C x2 + exit to these %d terminal(s), then exit %s? [y/N]: ", len(liveTargets), self)
			if !c.promptConfirm(opts.Confirm, prompt) {
				return fmt.Errorf("space close aborted")
			}
		}
	}

	if len(liveTargets) > 0 {
		if !c.Quiet {
			fmt.Fprintf(c.ErrOut, "🛑 Closing %d terminal(s) in space %q...\n", len(liveTargets), currentSpace.Name)
		}

		nowFn := c.Now
		if nowFn == nil {
			nowFn = time.Now
		}
		deadline := nowFn().Add(timeout)
		maxPolls := int(timeout/pollInterval) + 1
		remaining := liveTargets

		if err := c.sendExitSequence(ctx, remaining); err != nil {
			return err
		}

		for attempt := 0; attempt < maxPolls; attempt++ {
			var stillLive []spaceTarget
			for _, t := range remaining {
				live, err := c.isTerminalLive(ctx, t.Terminal)
				if err != nil || live {
					stillLive = append(stillLive, t)
				}
			}
			remaining = stillLive
			if len(remaining) == 0 {
				break
			}
			if !nowFn().Before(deadline) {
				break
			}
			if err := c.Sleep(ctx, pollInterval); err != nil {
				return err
			}
			// Re-send Ctrl+C x2 + exit periodically for remaining live terminals
			// (e.g. nested ssh/tmux sessions where one exit only peels one layer).
			if (attempt+1)%3 == 0 {
				if err := c.sendExitSequence(ctx, remaining); err != nil {
					return err
				}
			}
		}

		if len(remaining) > 0 {
			var names []string
			for _, t := range remaining {
				names = append(names, t.Terminal)
			}
			return fmt.Errorf("kept current terminal %s open: %d terminal(s) still live (%s)",
				self, len(remaining), strings.Join(names, ", "))
		}
	}

	if !c.Quiet {
		fmt.Fprintf(c.ErrOut, "✅ All other terminals in space %q exited. Exiting %s...\n", currentSpace.Name, self)
	}
	if _, err := c.runCmdEnv(ctx, []string{"HC_TERMINAL_ID"}, "hc", "send", "--", self, "exit"); err != nil {
		return fmt.Errorf("failed to exit current terminal %s: %w", self, err)
	}
	return nil
}

func (c *Client) sendExitSequence(ctx context.Context, targets []spaceTarget) error {
	for _, t := range targets {
		_, _ = c.runCmdEnv(ctx, []string{"HC_TERMINAL_ID"}, "hc", "keys", "--", t.Terminal, "ctrl+c")
	}
	if err := c.Sleep(ctx, 150*time.Millisecond); err != nil {
		return err
	}
	for _, t := range targets {
		_, _ = c.runCmdEnv(ctx, []string{"HC_TERMINAL_ID"}, "hc", "keys", "--", t.Terminal, "ctrl+c")
	}
	if err := c.Sleep(ctx, 250*time.Millisecond); err != nil {
		return err
	}
	for _, t := range targets {
		if _, err := c.runCmdEnv(ctx, []string{"HC_TERMINAL_ID"}, "hc", "send", "--", t.Terminal, "exit"); err != nil {
			fmt.Fprintf(c.ErrOut, "⚠️  Failed to send exit to %s: %v\n", t.Terminal, err)
		}
	}
	return nil
}

func (c *Client) isTerminalLive(ctx context.Context, terminal string) (bool, error) {
	out, err := c.runCmd(ctx, "hc", "get", "--json", terminal)
	if err != nil {
		if strings.Contains(err.Error(), "not_found") {
			return false, nil
		}
		return true, err
	}
	var info TerminalInfo
	if uErr := json.Unmarshal(out, &info); uErr != nil {
		return true, uErr
	}
	return info.State == "live", nil
}

func (c *Client) promptConfirm(custom func(string) bool, prompt string) bool {
	if custom != nil {
		return custom(prompt)
	}
	fmt.Fprint(c.ErrOut, prompt)
	var answer string
	_, _ = fmt.Scanln(&answer)
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}
