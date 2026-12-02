package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"agents_management/internal/herdr"
)

const herdrHelp = `Usage: am hc <subcommand> [arguments] [options]
       am herdr <subcommand> [arguments] [options]

Interact with Herdr (hc / herdr-app) terminal panes and partner agents.
Only enabled when 'hc' is available in PATH.

Subcommands:
  probe [target]           Inspect basic info of a pane/terminal (default: partner)
  read [target] [options]  Read screen & history of a pane/terminal (default: partner)
  send <message> [options] Send text to a pane/terminal, with optional loop & delays
  space exit [options]     Exit all other terminals in current space, then exit self (alias: close)
  exit [options]           Alias for 'am hc space exit'

Target Resolution:
  p, partner               Other panel in the same tab as $HC_TERMINAL_ID (prefers agent panel)
  <pane-id>                Herdr pane ID (e.g. pa1fdf... or macmini/pd5aab...), mapped via herdr-app ls
  <terminal-id|name>       Direct hc terminal address (e.g. t1z, macmini/t10)

Use 'am hc <subcommand> --help' for detailed options.`

const herdrProbeHelp = `Usage: am hc probe [target] [options]

Inspect basic info of the target Herdr panel/terminal (combines 'hc get --json' and 'herdr-app ls').
If [target] is omitted, defaults to 'partner' ('p').

Options:
  --json      Output combined JSON metadata
  -h, --help  Show help`

const herdrReadHelp = `Usage: am hc read [target] [options]

Print the screen and scrollback history of the target panel via 'hc read'.
If [target] is omitted, defaults to 'partner' ('p').

Options:
  --lines, -n <N>   Lines of history above the screen (passed to 'hc read --lines')
  --json            JSON output (passed to 'hc read --json')
  -h, --help        Show help

Additional flags are passed through directly to 'hc read'.`

const herdrSendHelp = `Usage: am hc send <message> [options]
       am hc send -f <path> [options]

Send text to a Herdr panel via 'hc send' and press Enter.
Pass "" as <message> to send an Enter key press.

Target & Input:
  -t, --target <target>    Target panel/terminal (default: partner)
  -f, --file <path>        Read message content from file ('-' for stdin)

Schedule Options:
  -d, --delay <dur|time>   Wait before first send (e.g. 30s, 1m, 13:40, or 13:40:30)
  -i, --interval <dur>     Wait between consecutive sends in a loop (e.g. 10s, 1m)
  -n, --count <N>          Number of times to send (default: 1; 0 = infinite)
      --loop               Repeat indefinitely until interrupted (Ctrl+C)
      --stop-on-error      Abort loop immediately if a send fails (default: log & continue)

Wait & hc Pass-through Options:
  -w, --wait [sec|dur]     Wait for the turn to finish (optional timeout, e.g. -w or -w 30)
      --force              Pass '--force' to 'hc send'
      --if <idle|working>  Pass '--if <status>' to 'hc send'
      --json               Pass '--json' to 'hc send'
  -h, --help               Show help`

const herdrSpaceHelp = `Usage: am hc space <subcommand> [options]

Manage the current Herdr space.

Subcommands:
  exit [-y] [--timeout <dur>]   Exit all other terminals in current space (Ctrl+C x2 + exit),
                                then exit current terminal only if all others exited cleanly
  close                         Alias for 'exit'`

const herdrSpaceExitHelp = `Usage: am hc space exit [options]
       am hc space close [options]

Find all other live terminals in the same Herdr space as $HC_TERMINAL_ID,
send Ctrl+C twice followed by 'exit' to each of them (retrying for nested
ssh/tmux sessions), and wait for them to exit.
If all other terminals exit cleanly, exits the current terminal as well;
otherwise keeps the current terminal open and reports remaining live terminals.

Options:
  -y, --yes            Skip confirmation prompt
      --timeout <dur>  Max wait time for other terminals to exit (default: 10s)
  -h, --help           Show help`

func handleHerdr(args []string, showHelp bool, verbose, quiet bool) {
	if len(args) == 0 {
		if showHelp {
			fmt.Println(herdrHelp)
			return
		}
		if !herdr.IsAvailable() {
			fmt.Fprintln(os.Stderr, "Error: 'hc' command not found in PATH; 'am hc' / 'am herdr' requires 'hc'.")
			os.Exit(1)
		}
		fmt.Println(herdrHelp)
		return
	}

	sub := args[0]
	subArgs := args[1:]

	if showHelp {
		switch sub {
		case "probe":
			fmt.Println(herdrProbeHelp)
		case "read":
			fmt.Println(herdrReadHelp)
		case "send":
			fmt.Println(herdrSendHelp)
		case "exit":
			fmt.Println(herdrSpaceExitHelp)
		case "space":
			if len(subArgs) > 0 && (subArgs[0] == "exit" || subArgs[0] == "close") {
				fmt.Println(herdrSpaceExitHelp)
			} else {
				fmt.Println(herdrSpaceHelp)
			}
		default:
			fmt.Println(herdrHelp)
		}
		return
	}

	if !herdr.IsAvailable() {
		fmt.Fprintln(os.Stderr, "Error: 'hc' command not found in PATH; 'am hc' / 'am herdr' requires 'hc'.")
		os.Exit(1)
	}

	client := herdr.NewClient(verbose, quiet)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "probe":
		handleHerdrProbe(ctx, client, subArgs)
	case "read":
		handleHerdrRead(ctx, client, subArgs)
	case "send":
		handleHerdrSend(ctx, client, subArgs)
	case "exit":
		handleHerdrSpace(ctx, client, append([]string{"exit"}, subArgs...))
	case "space":
		handleHerdrSpace(ctx, client, subArgs)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown 'am hc' subcommand %q\n\n%s\n", sub, herdrHelp)
		os.Exit(1)
	}
}

func handleHerdrSpace(ctx context.Context, client *herdr.Client, args []string) {
	if len(args) == 0 {
		fmt.Println(herdrSpaceHelp)
		return
	}
	sub := args[0]
	subArgs := args[1:]
	switch sub {
	case "exit", "close":
		opts := herdr.SpaceCloseOptions{
			Timeout: 10 * time.Second,
		}
		for i := 0; i < len(subArgs); i++ {
			a := subArgs[i]
			switch {
			case a == "-y" || a == "--yes":
				opts.Yes = true
			case a == "--timeout":
				if i+1 >= len(subArgs) {
					fmt.Fprintln(os.Stderr, "Error: --timeout requires a duration")
					os.Exit(1)
				}
				i++
				d, err := herdr.ParseDuration(subArgs[i])
				if err != nil || d <= 0 {
					fmt.Fprintf(os.Stderr, "Error: invalid --timeout %q\n", subArgs[i])
					os.Exit(1)
				}
				opts.Timeout = d
			case strings.HasPrefix(a, "--timeout="):
				val := strings.SplitN(a, "=", 2)[1]
				d, err := herdr.ParseDuration(val)
				if err != nil || d <= 0 {
					fmt.Fprintf(os.Stderr, "Error: invalid --timeout %q\n", val)
					os.Exit(1)
				}
				opts.Timeout = d
			default:
				fmt.Fprintf(os.Stderr, "Error: unknown argument %q for 'am hc space %s'\n", a, sub)
				os.Exit(1)
			}
		}
		if err := client.SpaceClose(ctx, opts); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown 'am hc space' subcommand %q\n\n%s\n", sub, herdrSpaceHelp)
		os.Exit(1)
	}
}

func handleHerdrProbe(ctx context.Context, client *herdr.Client, args []string) {
	var target string
	var jsonOut bool

	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown flag %q for 'am hc probe'\n", a)
				os.Exit(1)
			}
			if target != "" {
				fmt.Fprintf(os.Stderr, "Error: unexpected extra argument %q\n", a)
				os.Exit(1)
			}
			target = a
		}
	}

	if err := client.Probe(ctx, target, jsonOut); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleHerdrRead(ctx context.Context, client *herdr.Client, args []string) {
	var target string
	var extra []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-n" || a == "--lines":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "Error: %s requires a value\n", a)
				os.Exit(1)
			}
			i++
			extra = append(extra, "--lines", args[i])
		case strings.HasPrefix(a, "-n=") || strings.HasPrefix(a, "--lines="):
			val := strings.SplitN(a, "=", 2)[1]
			extra = append(extra, "--lines", val)
		case strings.HasPrefix(a, "-"):
			extra = append(extra, a)
		default:
			if target != "" {
				fmt.Fprintf(os.Stderr, "Error: unexpected extra argument %q\n", a)
				os.Exit(1)
			}
			target = a
		}
	}

	if err := client.Read(ctx, herdr.ReadOptions{
		Target:    target,
		ExtraArgs: extra,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func handleHerdrSend(ctx context.Context, client *herdr.Client, args []string) {
	opts := herdr.SendOptions{
		Count: 1,
	}
	var msgParts []string
	var msgFile string
	afterDoubleDash := false

	nextVal := func(i *int, flag string) string {
		if *i+1 >= len(args) {
			fmt.Fprintf(os.Stderr, "Error: %s requires a value\n", flag)
			os.Exit(1)
		}
		*i++
		return args[*i]
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		if afterDoubleDash {
			msgParts = append(msgParts, a)
			continue
		}
		if a == "--" {
			afterDoubleDash = true
			continue
		}

		var key, val string
		hasEq := false
		if strings.HasPrefix(a, "-") && strings.Contains(a, "=") {
			parts := strings.SplitN(a, "=", 2)
			key, val = parts[0], parts[1]
			hasEq = true
		} else {
			key = a
		}

		switch key {
		case "--target", "-t":
			if !hasEq {
				val = nextVal(&i, key)
			}
			opts.Target = val
		case "--file", "-f":
			if !hasEq {
				val = nextVal(&i, key)
			}
			msgFile = val
		case "--count", "-n":
			if !hasEq {
				val = nextVal(&i, key)
			}
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				fmt.Fprintf(os.Stderr, "Error: invalid --count value %q (must be >= 0)\n", val)
				os.Exit(1)
			}
			if n == 0 {
				opts.Infinite = true
			} else {
				opts.Count = n
			}
		case "--loop":
			opts.Infinite = true
		case "--delay", "-d":
			if !hasEq {
				val = nextVal(&i, key)
			}
			d, err := herdr.ParseDelay(val, time.Now())
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			opts.InitialDelay = d
		case "--interval", "-i":
			if !hasEq {
				val = nextVal(&i, key)
			}
			d, err := herdr.ParseDuration(val)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			opts.Interval = d
		case "--stop-on-error":
			opts.StopOnError = true
		case "--wait", "-w":
			opts.ExtraArgs = append(opts.ExtraArgs, "--wait")
			if hasEq {
				sec, ok := parseOptionalWaitTimeout(val)
				if !ok {
					fmt.Fprintf(os.Stderr, "Error: invalid %s timeout value %q\n", key, val)
					os.Exit(1)
				}
				opts.ExtraArgs = append(opts.ExtraArgs, "--timeout", sec)
			} else if i+1 < len(args) {
				if sec, ok := parseOptionalWaitTimeout(args[i+1]); ok {
					i++
					opts.ExtraArgs = append(opts.ExtraArgs, "--timeout", sec)
				}
			}
		case "--force", "--json":
			opts.ExtraArgs = append(opts.ExtraArgs, key)
		case "--if":
			if !hasEq {
				val = nextVal(&i, key)
			}
			opts.ExtraArgs = append(opts.ExtraArgs, key, val)
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "Error: unknown flag %q for 'am hc send'\n", a)
				os.Exit(1)
			}
			msgParts = append(msgParts, a)
		}
	}

	if msgFile != "" && len(msgParts) > 0 {
		fmt.Fprintln(os.Stderr, "Error: cannot specify both <message> and --file")
		os.Exit(1)
	}
	if msgFile != "" {
		msg, err := herdr.ReadMessageFile(msgFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		opts.Message = msg
	} else {
		if len(msgParts) == 0 {
			fmt.Fprintf(os.Stderr, "Error: missing <message> or -f <file> for 'am hc send'\n\n%s\n", herdrSendHelp)
			os.Exit(1)
		}
		opts.Message = strings.Join(msgParts, " ")
	}

	if err := client.Send(ctx, opts); err != nil {
		if err == context.Canceled {
			fmt.Fprintln(os.Stderr, "\n⏹️  Interrupted.")
			os.Exit(130)
		}
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	_ = time.Second
}

func parseOptionalWaitTimeout(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return s, true
	}
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, "s") || strings.HasSuffix(lower, "m") || strings.HasSuffix(lower, "h") {
		if d, err := herdr.ParseDuration(lower); err == nil && d >= 0 {
			return strconv.Itoa(int(d.Seconds())), true
		}
	}
	return "", false
}
