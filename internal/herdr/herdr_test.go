package herdr

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type mockCall struct {
	name string
	args []string
}

type mockResponse struct {
	stdout string
	stderr string
	err    error
}

type mockRunner struct {
	calls     []mockCall
	handler   func(callIdx int, name string, args []string) mockResponse
}

func (m *mockRunner) Run(_ context.Context, name string, args ...string) ([]byte, []byte, error) {
	idx := len(m.calls)
	m.calls = append(m.calls, mockCall{name: name, args: append([]string(nil), args...)})
	resp := m.handler(idx, name, args)
	return []byte(resp.stdout), []byte(resp.stderr), resp.err
}

const sampleAppListJSON = `{
  "spaces": [
    {
      "id": "sp1",
      "name": "agents_management",
      "tabs": [
        {
          "id": "tb1",
          "name": "1",
          "terminals": [
            {"terminal": "t1z", "pane": "pa1fdf05de7866ba7db59e1541bdfaa2f", "status": "working", "app": "antigravity", "sub_agents": []},
            {"terminal": "t20", "pane": "p5f8a57134ef2f6ea6f746ccb7c5dbbbc", "status": null, "app": null, "sub_agents": []},
            {"terminal": "t21", "pane": "pef5b8c272be09b4ae55f1764f9117c0f", "status": "idle", "app": "codex", "sub_agents": []}
          ]
        },
        {
          "id": "tb2",
          "name": "2",
          "terminals": [
            {"terminal": "t30", "pane": "p00000000000000000000000000000030", "status": null, "app": null, "sub_agents": []}
          ]
        }
      ]
    },
    {
      "id": "macmini/sp2",
      "name": "magazine",
      "tabs": [
        {
          "id": "macmini/tb1",
          "name": "1",
          "terminals": [
            {"terminal": "macmini/t10", "pane": "macmini/pd5aabea92a284bef96ed3bb0cd1ccec8", "status": null, "app": null, "sub_agents": []}
          ]
        }
      ]
    }
  ]
}`

func newTestClient(r *mockRunner) (*Client, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &Client{
		Runner:         r,
		SelfTerminalID: "t1z",
		Out:            &out,
		ErrOut:         &errOut,
		Sleep:          func(context.Context, time.Duration) error { return nil },
	}, &out, &errOut
}

func TestResolveTargetPartnerPrefersAgent(t *testing.T) {
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" && len(args) == 1 && args[0] == "ls" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			return mockResponse{err: errors.New("unexpected call")}
		},
	}
	c, _, _ := newTestClient(r)

	for _, input := range []string{"", "p", "partner", "PARTNER"} {
		res, err := c.ResolveTarget(context.Background(), input)
		if err != nil {
			t.Fatalf("ResolveTarget(%q) failed: %v", input, err)
		}
		if res.Terminal != "t21" {
			t.Fatalf("ResolveTarget(%q) = %q, want t21 (agent panel)", input, res.Terminal)
		}
		if res.App != "codex" {
			t.Fatalf("ResolveTarget(%q).App = %q, want codex", input, res.App)
		}
	}
}

func TestResolveTargetPartnerErrors(t *testing.T) {
	r := &mockRunner{
		handler: func(_ int, _ string, _ []string) mockResponse {
			return mockResponse{stdout: sampleAppListJSON}
		},
	}
	c, _, _ := newTestClient(r)
	c.SelfTerminalID = "t30"
	if _, err := c.ResolveTarget(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "no partner panel") {
		t.Fatalf("expected no partner panel error, got %v", err)
	}

	c.SelfTerminalID = ""
	if _, err := c.ResolveTarget(context.Background(), "p"); err == nil || !strings.Contains(err.Error(), "HC_TERMINAL_ID") {
		t.Fatalf("expected HC_TERMINAL_ID error, got %v", err)
	}
}

func TestResolveTargetPaneAndTerminal(t *testing.T) {
	r := &mockRunner{
		handler: func(_ int, _ string, _ []string) mockResponse {
			return mockResponse{stdout: sampleAppListJSON}
		},
	}
	c, _, _ := newTestClient(r)

	res, err := c.ResolveTarget(context.Background(), "macmini/pd5aabea92a284bef96ed3bb0cd1ccec8")
	if err != nil {
		t.Fatalf("ResolveTarget(pane) failed: %v", err)
	}
	if res.Terminal != "macmini/t10" {
		t.Fatalf("got terminal %q, want macmini/t10", res.Terminal)
	}

	res2, err := c.ResolveTarget(context.Background(), "t20")
	if err != nil {
		t.Fatalf("ResolveTarget(t20) failed: %v", err)
	}
	if res2.Terminal != "t20" {
		t.Fatalf("got terminal %q, want t20", res2.Terminal)
	}
	if len(r.calls) != 1 {
		t.Fatalf("expected direct terminal target to skip herdr-app ls, calls=%d", len(r.calls))
	}
}

func TestProbeAndRead(t *testing.T) {
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			if name == "hc" && args[0] == "get" {
				return mockResponse{stdout: `{"address":"t21","cols":120,"rows":40,"cwd":"/tmp/work","state":"live","turn":5,"keep":true,"status":{"app":"codex","state":"idle","msg":"ready"}}`}
			}
			if name == "hc" && args[0] == "read" {
				return mockResponse{stdout: "hello from pane\n"}
			}
			return mockResponse{err: errors.New("unexpected")}
		},
	}
	c, out, _ := newTestClient(r)

	if err := c.Probe(context.Background(), "p", false); err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "Terminal:   t21") || !strings.Contains(got, "codex [idle]") {
		t.Fatalf("unexpected probe output:\n%s", got)
	}

	out.Reset()
	if err := c.Read(context.Background(), ReadOptions{Target: "p", ExtraArgs: []string{"--lines", "50"}}); err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if out.String() != "hello from pane\n" {
		t.Fatalf("unexpected read output: %q", out.String())
	}
	lastCall := r.calls[len(r.calls)-1]
	wantArgs := []string{"read", "--lines", "50", "t21"}
	if strings.Join(lastCall.args, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("hc read args = %v, want %v", lastCall.args, wantArgs)
	}
}

func TestSendLoopDelaysAndErrorHandling(t *testing.T) {
	var sleeps []time.Duration
	sendAttempts := 0
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			if name == "hc" && args[0] == "send" {
				sendAttempts++
				if sendAttempts == 2 {
					return mockResponse{stderr: "blocked", err: errors.New("exit 1")}
				}
				return mockResponse{}
			}
			return mockResponse{err: errors.New("unexpected")}
		},
	}
	c, _, _ := newTestClient(r)
	c.Sleep = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return nil
	}

	// Default behavior: continue on error during loop
	err := c.Send(context.Background(), SendOptions{
		Target:       "p",
		Message:      "continue",
		Count:        3,
		InitialDelay: 2 * time.Second,
		Interval:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("expected loop send to continue on error by default, got: %v", err)
	}
	if sendAttempts != 3 {
		t.Fatalf("sendAttempts = %d, want 3", sendAttempts)
	}
	if len(sleeps) != 3 || sleeps[0] != 2*time.Second || sleeps[1] != 5*time.Second || sleeps[2] != 5*time.Second {
		t.Fatalf("unexpected sleep sequence: %v", sleeps)
	}

	// With StopOnError: abort on 2nd failure
	sendAttempts = 0
	err = c.Send(context.Background(), SendOptions{
		Target:      "t21",
		Message:     "continue",
		Count:       3,
		StopOnError: true,
	})
	if err == nil {
		t.Fatal("expected error with StopOnError=true")
	}
	if sendAttempts != 2 {
		t.Fatalf("sendAttempts = %d, want 2", sendAttempts)
	}
}

type envMockRunner struct {
	mockRunner
	capturedEnv  []string
	capturedArgs []string
}

func (m *envMockRunner) RunWithEnv(_ context.Context, env []string, _ string, args ...string) ([]byte, []byte, error) {
	m.capturedEnv = append([]string(nil), env...)
	m.capturedArgs = append([]string(nil), args...)
	return nil, nil, nil
}

func TestSendStripsHCTerminalIDAndInsertsDoubleDash(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "t20")
	r := &envMockRunner{}
	c, _, _ := newTestClient(&r.mockRunner)
	c.Runner = r

	err := c.Send(context.Background(), SendOptions{
		Target:  "t21",
		Message: "-hello",
		Count:   1,
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	for _, e := range r.capturedEnv {
		if strings.HasPrefix(e, "HC_TERMINAL_ID=") {
			t.Fatalf("expected HC_TERMINAL_ID to be stripped from hc send env, got %q", e)
		}
	}

	wantArgs := []string{"send", "--", "t21", "-hello"}
	if strings.Join(r.capturedArgs, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("hc send args = %v, want %v", r.capturedArgs, wantArgs)
	}
}

func TestReadMessageFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "msg.txt")
	if err := os.WriteFile(p, []byte("line1\nline2\n\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadMessageFile(p)
	if err != nil {
		t.Fatalf("ReadMessageFile failed: %v", err)
	}
	if got != "line1\nline2" {
		t.Fatalf("got %q, want %q", got, "line1\\nline2")
	}

	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, []byte("\n"), 0644); err != nil {
		t.Fatal(err)
	}
	emptyGot, err := ReadMessageFile(emptyPath)
	if err != nil {
		t.Fatalf("expected empty file to succeed, got %v", err)
	}
	if emptyGot != "" {
		t.Fatalf("got %q, want empty string", emptyGot)
	}
}

func TestSendEmptyMessagePressesEnter(t *testing.T) {
	r := &envMockRunner{}
	c, _, _ := newTestClient(&r.mockRunner)
	c.Runner = r

	if err := c.Send(context.Background(), SendOptions{
		Target:  "t21",
		Message: "",
		Count:   1,
	}); err != nil {
		t.Fatalf("Send empty failed: %v", err)
	}

	wantArgs := []string{"keys", "--", "t21", "enter"}
	if strings.Join(r.capturedArgs, " ") != strings.Join(wantArgs, " ") {
		t.Fatalf("empty message args = %v, want %v", r.capturedArgs, wantArgs)
	}
}

func TestSendInitialDelayEffectiveTimeThreshold(t *testing.T) {
	r := &envMockRunner{}
	c, _, errOut := newTestClient(&r.mockRunner)
	c.Runner = r
	fixedNow := time.Date(2026, 12, 2, 23, 30, 0, 0, time.Local)
	c.Now = func() time.Time { return fixedNow }

	// Exactly 30m: no effective-at timestamp
	if err := c.Send(context.Background(), SendOptions{
		Target:       "t21",
		Message:      "hi",
		Count:        1,
		InitialDelay: 30 * time.Minute,
	}); err != nil {
		t.Fatalf("Send 30m failed: %v", err)
	}
	if strings.Contains(errOut.String(), "effective at") {
		t.Fatalf("did not expect effective time for <=30m delay, got %q", errOut.String())
	}

	// 45m crossing midnight: includes date and time
	errOut.Reset()
	if err := c.Send(context.Background(), SendOptions{
		Target:       "t21",
		Message:      "hi",
		Count:        1,
		InitialDelay: 45 * time.Minute,
	}); err != nil {
		t.Fatalf("Send 45m failed: %v", err)
	}
	if !strings.Contains(errOut.String(), "effective at 2026-12-03 00:15:00") {
		t.Fatalf("expected next-day effective time, got %q", errOut.String())
	}

	// >30m same day: includes HH:MM:SS and rounds sub-second display
	errOut.Reset()
	c.Now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local) }
	if err := c.Send(context.Background(), SendOptions{
		Target:       "t21",
		Message:      "hi",
		Count:        1,
		InitialDelay: 40*time.Minute + 52109*time.Microsecond,
	}); err != nil {
		t.Fatalf("Send 40m failed: %v", err)
	}
	if !strings.Contains(errOut.String(), "Waiting 40m before sending to t21 (effective at 10:40:00)") {
		t.Fatalf("expected rounded duration and same-day effective time, got %q", errOut.String())
	}

	// Whole hours omit trailing 0m0s
	errOut.Reset()
	if err := c.Send(context.Background(), SendOptions{
		Target:       "t21",
		Message:      "hi",
		Count:        1,
		InitialDelay: 2 * time.Hour,
	}); err != nil {
		t.Fatalf("Send 2h failed: %v", err)
	}
	if !strings.Contains(errOut.String(), "Waiting 2h before sending to t21 (effective at 12:00:00)") {
		t.Fatalf("expected 2h without 0m0s, got %q", errOut.String())
	}
}

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"5s", 5 * time.Second, false},
		{"10", 10 * time.Second, false},
		{"1m30s", 90 * time.Second, false},
		{"-1s", 0, true},
		{"abc", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseDuration(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseDuration(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("ParseDuration(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseDelay(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 46, 0, 0, time.Local)
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"30s", 30 * time.Second, false},
		{"13:40", 2*time.Hour + 54*time.Minute, false},
		{"13:40:15", 2*time.Hour + 54*time.Minute + 15*time.Second, false},
		// Already passed today -> rolls over to nearest upcoming tomorrow
		{"10:00", 23*time.Hour + 14*time.Minute, false},
		// Exactly now -> next day
		{"10:46", 24 * time.Hour, false},
		{"25:00", 0, true},
		{"13:60", 0, true},
		{"13:40:60", 0, true},
		{"1:2:3:4", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseDelay(tc.in, now)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseDelay(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("ParseDelay(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSpaceCloseAllExitAndPartialKeepOpen(t *testing.T) {
	// sampleAppListJSON has space "agents_management" with t1z (self), t20, t21, t30.
	// Suppose t30 is already finished; t20 & t21 are live and exit after receiving "exit".
	exited := map[string]bool{"t30": true}
	var actions []string
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			if name == "hc" && args[0] == "get" {
				term := args[2]
				if exited[term] {
					return mockResponse{stdout: `{"address":"` + term + `","state":"finished"}`}
				}
				return mockResponse{stdout: `{"address":"` + term + `","state":"live"}`}
			}
			if name == "hc" && args[0] == "keys" {
				actions = append(actions, "keys:"+args[2]+":"+args[3])
				return mockResponse{}
			}
			if name == "hc" && args[0] == "send" {
				term := args[2]
				msg := args[3]
				actions = append(actions, "send:"+term+":"+msg)
				if msg == "exit" && term != "t1z" {
					exited[term] = true
				}
				return mockResponse{}
			}
			return mockResponse{err: errors.New("unexpected")}
		},
	}
	c, _, _ := newTestClient(r)

	err := c.SpaceClose(context.Background(), SpaceCloseOptions{
		Yes:          true,
		Timeout:      time.Second,
		PollInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("SpaceClose failed: %v", err)
	}

	// Verify t20 and t21 each got 2 ctrl+c and exit, t30 was skipped, and t1z got exit last.
	joined := strings.Join(actions, ",")
	if strings.Contains(joined, "t30") {
		t.Fatalf("expected already-finished t30 to be skipped, actions=%v", actions)
	}
	if actions[len(actions)-1] != "send:t1z:exit" {
		t.Fatalf("expected last action to exit self (t1z), actions=%v", actions)
	}

	// Case 2: t21 refuses to exit -> self (t1z) MUST NOT exit
	exited = map[string]bool{"t30": true}
	actions = nil
	r.handler = func(_ int, name string, args []string) mockResponse {
		if name == "herdr-app" {
			return mockResponse{stdout: sampleAppListJSON}
		}
		if name == "hc" && args[0] == "get" {
			term := args[2]
			if exited[term] {
				return mockResponse{stdout: `{"address":"` + term + `","state":"finished"}`}
			}
			return mockResponse{stdout: `{"address":"` + term + `","state":"live"}`}
		}
		if name == "hc" && args[0] == "keys" {
			return mockResponse{}
		}
		if name == "hc" && args[0] == "send" {
			term := args[2]
			msg := args[3]
			actions = append(actions, "send:"+term+":"+msg)
			if msg == "exit" && term == "t20" {
				exited[term] = true
			}
			// t21 stays live!
			return mockResponse{}
		}
		return mockResponse{err: errors.New("unexpected")}
	}
	err = c.SpaceClose(context.Background(), SpaceCloseOptions{
		Yes:          true,
		Timeout:      600 * time.Millisecond,
		PollInterval: 200 * time.Millisecond,
	})
	if err == nil || !strings.Contains(err.Error(), "t21") {
		t.Fatalf("expected error mentioning t21 still live, got %v", err)
	}
	for _, a := range actions {
		if a == "send:t1z:exit" {
			t.Fatalf("self t1z must NOT exit when t21 is still live, actions=%v", actions)
		}
	}
}

func TestSpaceCloseConfirmationAbort(t *testing.T) {
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			if name == "hc" && args[0] == "get" {
				return mockResponse{stdout: `{"address":"` + args[2] + `","state":"live"}`}
			}
			return mockResponse{err: errors.New("should not send keys/exit when aborted")}
		},
	}
	c, _, _ := newTestClient(r)
	err := c.SpaceClose(context.Background(), SpaceCloseOptions{
		Yes:     false,
		Confirm: func(string) bool { return false },
	})
	if err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatalf("expected abort error, got %v", err)
	}
}

func TestSpaceCloseNestedShellNeedsMultipleExits(t *testing.T) {
	// t21 has nested ssh/tmux so it only becomes finished after receiving 2 "exit" commands.
	exitCounts := map[string]int{}
	exited := map[string]bool{"t30": true, "t20": true}
	var selfExited bool
	r := &mockRunner{
		handler: func(_ int, name string, args []string) mockResponse {
			if name == "herdr-app" {
				return mockResponse{stdout: sampleAppListJSON}
			}
			if name == "hc" && args[0] == "get" {
				term := args[2]
				if exited[term] {
					return mockResponse{stdout: `{"address":"` + term + `","state":"finished"}`}
				}
				return mockResponse{stdout: `{"address":"` + term + `","state":"live"}`}
			}
			if name == "hc" && args[0] == "keys" {
				return mockResponse{}
			}
			if name == "hc" && args[0] == "send" {
				term := args[2]
				msg := args[3]
				if msg == "exit" {
					if term == "t1z" {
						selfExited = true
					} else {
						exitCounts[term]++
						if exitCounts[term] >= 2 {
							exited[term] = true
						}
					}
				}
				return mockResponse{}
			}
			return mockResponse{err: errors.New("unexpected")}
		},
	}
	c, _, _ := newTestClient(r)
	err := c.SpaceClose(context.Background(), SpaceCloseOptions{
		Yes:          true,
		Timeout:      3 * time.Second,
		PollInterval: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("expected nested exit to succeed after retry, got: %v", err)
	}
	if exitCounts["t21"] != 2 {
		t.Fatalf("expected t21 to receive 2 exits, got %d", exitCounts["t21"])
	}
	if !selfExited {
		t.Fatal("expected self t1z to exit once nested t21 exited")
	}
}
