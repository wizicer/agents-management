package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MoveRecord records a workspace relocation in move_history.json.
type MoveRecord struct {
	From    string `json:"from"`
	To      string `json:"to"`
	MovedAt string `json:"moved_at"`
}

func (m *Manager) moveHistoryFilePath() string {
	return filepath.Join(m.configDir, "move_history.json")
}

func (m *Manager) loadMoveHistoryUnlocked() ([]MoveRecord, error) {
	path := m.moveHistoryFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var records []MoveRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("corrupted move_history.json: %w", err)
	}
	return records, nil
}

func (m *Manager) saveMoveHistoryUnlocked(records []MoveRecord) error {
	if err := m.ensureDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(m.moveHistoryFilePath(), data, 0644)
}

// RecordMove unconditionally appends a workspace relocation record.
func (m *Manager) RecordMove(fromRel, toRel string) error {
	from := filepath.ToSlash(strings.TrimSpace(fromRel))
	to := filepath.ToSlash(strings.TrimSpace(toRel))
	if from == "" || to == "" || from == to {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	records, err := m.loadMoveHistoryUnlocked()
	if err != nil {
		return err
	}

	records = append(records, MoveRecord{
		From:    from,
		To:      to,
		MovedAt: time.Now().UTC().Format(time.RFC3339),
	})
	return m.saveMoveHistoryUnlocked(records)
}

// ListMoveHistory returns all recorded moves.
func (m *Manager) ListMoveHistory() ([]MoveRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadMoveHistoryUnlocked()
}

// ResolveMovedTarget follows a relocation chain from a historical path to its final target.
func (m *Manager) ResolveMovedTarget(fromRel string) (string, []MoveRecord, bool, error) {
	records, err := m.ListMoveHistory()
	if err != nil {
		return "", nil, false, err
	}

	curr := filepath.ToSlash(strings.TrimSpace(fromRel))
	if curr == "" {
		return "", nil, false, nil
	}

	var chain []MoveRecord
	visited := map[string]bool{curr: true}
	idx := 0
	for idx < len(records) {
		r := records[idx]
		if r.From == curr {
			chain = append(chain, r)
			if visited[r.To] {
				// Handle moves back to earlier paths chronologically without looping indefinitely.
				curr = r.To
				idx++
				continue
			}
			visited[r.To] = true
			curr = r.To
		}
		idx++
	}

	if len(chain) == 0 {
		return "", nil, false, nil
	}
	return curr, chain, true, nil
}

// FindHistoricalPathsFor finds paths that eventually moved to currentRel, newest first.
// Use these paths to locate a remote workspace still at a historical location.
func (m *Manager) FindHistoricalPathsFor(currentRel string) ([]MoveRecord, error) {
	records, err := m.ListMoveHistory()
	if err != nil {
		return nil, err
	}

	target := filepath.ToSlash(strings.TrimSpace(currentRel))
	if target == "" {
		return nil, nil
	}

	// Walk backward: a record whose destination is known adds its source as a predecessor.
	targets := map[string]bool{target: true}
	seenFrom := make(map[string]bool)
	var ancestors []MoveRecord

	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if targets[r.To] {
			if r.From != target && !seenFrom[r.From] {
				seenFrom[r.From] = true
				ancestors = append(ancestors, r)
				targets[r.From] = true
			}
		}
	}

	return ancestors, nil
}

// RenameWorkspaceSettings migrates settings from an old workspace key to a new one.
func (m *Manager) RenameWorkspaceSettings(oldRel, newRel string) error {
	oldKey := filepath.ToSlash(strings.TrimSpace(oldRel))
	newKey := filepath.ToSlash(strings.TrimSpace(newRel))
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}
	if s.Workspaces == nil {
		return nil
	}

	ws, ok := s.Workspaces[oldKey]
	if !ok {
		return nil
	}
	ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.Workspaces[newKey] = ws
	delete(s.Workspaces, oldKey)

	return m.saveSettingsUnlocked(s)
}
