package actions

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const maxTaskLines = 4000

// TaskStatus represents the lifecycle state of a managed action task.
type TaskStatus int

const (
	StatusRunning TaskStatus = iota
	StatusExited
)

// Task represents one launched background/foreground-tab action execution.
type Task struct {
	ID        int
	Action    Action
	Status    TaskStatus
	ExitCode  int
	StartedAt time.Time
	EndedAt   time.Time

	mu     sync.RWMutex
	lines  []string
	cancel context.CancelFunc
	pgid   int
}

// Snapshot returns a thread-safe copy of the task's current metadata and output lines.
func (t *Task) Snapshot() (status TaskStatus, exitCode int, started, ended time.Time, lines []string) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cp := make([]string, len(t.lines))
	copy(cp, t.lines)
	return t.Status, t.ExitCode, t.StartedAt, t.EndedAt, cp
}

// LineCount returns the current number of buffered output lines.
func (t *Task) LineCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.lines)
}

func (t *Task) appendLine(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lines = append(t.lines, line)
	if len(t.lines) > maxTaskLines {
		drop := len(t.lines) - maxTaskLines
		t.lines = append([]string(nil), t.lines[drop:]...)
	}
}

// Manager manages concurrent PM2-like action tasks and notifies listeners on updates.
type Manager struct {
	mu       sync.RWMutex
	nextID   int
	tasks    []*Task
	NotifyCh chan struct{}
}

// NewManager creates a new action task manager.
func NewManager() *Manager {
	return &Manager{
		nextID:   1,
		NotifyCh: make(chan struct{}, 64),
	}
}

func (m *Manager) notify() {
	select {
	case m.NotifyCh <- struct{}{}:
	default:
	}
}

// Tasks returns a snapshot slice of all managed tasks in creation order.
func (m *Manager) Tasks() []*Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Task, len(m.tasks))
	copy(out, m.tasks)
	return out
}

// RunningCount returns how many tasks are currently running.
func (m *Manager) RunningCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, t := range m.tasks {
		t.mu.RLock()
		if t.Status == StatusRunning {
			n++
		}
		t.mu.RUnlock()
	}
	return n
}

// Start launches action in its own process group, reusing the existing tab
// for the same action: if already running, returns it; if exited, re-runs it in place.
func (m *Manager) Start(action Action) *Task {
	norm := normalizeCmd(action.Command)
	ctx, cancel := context.WithCancel(context.Background())

	m.mu.Lock()
	for _, existing := range m.tasks {
		if normalizeCmd(existing.Action.Command) == norm && existing.Action.Cwd == action.Cwd {
			existing.mu.Lock()
			if existing.Status == StatusRunning {
				existing.mu.Unlock()
				m.mu.Unlock()
				cancel()
				return existing
			}
			existing.Action = action
			existing.Status = StatusRunning
			existing.ExitCode = 0
			existing.StartedAt = time.Now()
			existing.EndedAt = time.Time{}
			existing.cancel = cancel
			existing.pgid = 0
			existing.mu.Unlock()

			existing.appendLine("")
			existing.appendLine(fmt.Sprintf("=== Re-run at %s ===", existing.StartedAt.Format("15:04:05")))
			existing.appendLine(fmt.Sprintf("$ %s  (cwd: %s)", action.Command, action.Cwd))
			existing.appendLine(strings.Repeat("-", 60))
			m.mu.Unlock()

			go m.runTask(ctx, existing)
			m.notify()
			return existing
		}
	}

	id := m.nextID
	m.nextID++
	t := &Task{
		ID:        id,
		Action:    action,
		Status:    StatusRunning,
		StartedAt: time.Now(),
		cancel:    cancel,
	}
	t.appendLine(fmt.Sprintf("$ %s  (cwd: %s)", action.Command, action.Cwd))
	t.appendLine(strings.Repeat("-", 60))
	m.tasks = append(m.tasks, t)
	m.mu.Unlock()

	go m.runTask(ctx, t)
	m.notify()
	return t
}

func (m *Manager) runTask(ctx context.Context, t *Task) {
	cmd := exec.Command("sh", "-c", t.Action.Command)
	if t.Action.Cwd != "" {
		cmd.Dir = t.Action.Cwd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		t.appendLine(fmt.Sprintf("❌ Failed to start: %v", err))
		t.mu.Lock()
		t.Status = StatusExited
		t.ExitCode = 1
		t.EndedAt = time.Now()
		t.mu.Unlock()
		m.notify()
		return
	}

	t.mu.Lock()
	if cmd.Process != nil {
		t.pgid = cmd.Process.Pid
	}
	t.mu.Unlock()

	// Watch context cancellation and terminate the entire process group.
	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			t.mu.RLock()
			pgid := t.pgid
			t.mu.RUnlock()
			if pgid > 0 {
				_ = syscall.Kill(-pgid, syscall.SIGTERM)
				time.AfterFunc(800*time.Millisecond, func() {
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
				})
			}
		case <-doneWatch:
		}
	}()

	scanDone := make(chan struct{})
	go func() {
		defer close(scanDone)
		scanner := bufio.NewScanner(pr)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			t.appendLine(line)
			m.notify()
		}
	}()

	waitErr := cmd.Wait()
	_ = pw.Close()
	<-scanDone
	_ = pr.Close()
	close(doneWatch)

	exitCode := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			exitCode = 1
		}
	}

	t.mu.Lock()
	t.Status = StatusExited
	t.ExitCode = exitCode
	t.EndedAt = time.Now()
	t.mu.Unlock()
	t.appendLine(strings.Repeat("-", 60))
	t.appendLine(fmt.Sprintf("⏹ Exited with code %d (duration: %s)", exitCode, t.EndedAt.Sub(t.StartedAt).Round(time.Millisecond)))
	m.notify()
}

// Kill terminates a running task by ID.
func (m *Manager) Kill(id int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.tasks {
		if t.ID == id {
			t.mu.RLock()
			running := t.Status == StatusRunning
			cancel := t.cancel
			t.mu.RUnlock()
			if running && cancel != nil {
				cancel()
				return true
			}
			return false
		}
	}
	return false
}

// ClearFinished removes all exited tasks and returns the count removed.
func (m *Manager) ClearFinished() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	var kept []*Task
	removed := 0
	for _, t := range m.tasks {
		t.mu.RLock()
		st := t.Status
		t.mu.RUnlock()
		if st == StatusRunning {
			kept = append(kept, t)
		} else {
			removed++
		}
	}
	m.tasks = kept
	if removed > 0 {
		m.notify()
	}
	return removed
}

// StopAll cancels all currently running tasks.
func (m *Manager) StopAll() {
	m.mu.RLock()
	tasks := make([]*Task, len(m.tasks))
	copy(tasks, m.tasks)
	m.mu.RUnlock()
	for _, t := range tasks {
		t.mu.RLock()
		running := t.Status == StatusRunning
		cancel := t.cancel
		t.mu.RUnlock()
		if running && cancel != nil {
			cancel()
		}
	}
}
