package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MoveRecord 记录一次工作区路径迁移事件 (存于 ~/.config/agents-management/move_history.json)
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

// RecordMove 无条件追加一条工作区迁移记录到 move_history.json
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

// ListMoveHistory 返回所有历史移动记录
func (m *Manager) ListMoveHistory() ([]MoveRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadMoveHistoryUnlocked()
}

// ResolveMovedTarget 给定历史路径 fromRel，顺着迁移链 (A -> B -> C) 解析出最终目标路径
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
				// 出现环路（例如用户曾移回原路径），允许按时间顺序继续或停止防死循环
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

// FindHistoricalPathsFor 给定当前路径 currentRel，反向查找所有最终迁移到此路径的历史记录（按最近优先）
// 用于在远端找不到 currentRel 时，识别远端是否仍停留在过去的旧路径上
func (m *Manager) FindHistoricalPathsFor(currentRel string) ([]MoveRecord, error) {
	records, err := m.ListMoveHistory()
	if err != nil {
		return nil, err
	}

	target := filepath.ToSlash(strings.TrimSpace(currentRel))
	if target == "" {
		return nil, nil
	}

	// 逆序回溯：如果 rec.To == 当前关注的集合，则 rec.From 也是有效历史前驱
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

// RenameWorkspaceSettings 将 settings.json 中旧工作区 Key 下的配置迁移到新工作区 Key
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
