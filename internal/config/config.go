package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ManagedNode 记录受控节点信息
type ManagedNode struct {
	Name    string `json:"name"`
	AddedAt string `json:"added_at"`
}

// NodesConfig 对应 nodes.json
type NodesConfig struct {
	Nodes []ManagedNode `json:"nodes"`
}

// GrantRecord 记录本地权限账本中的单条授权条目
type GrantRecord struct {
	From        string `json:"from"`
	To          string `json:"to"`
	KeyType     string `json:"key_type,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	GrantedAt   string `json:"granted_at"`
}

// AuthLedger 对应 auth_ledger.json
type AuthLedger struct {
	Version   int           `json:"version"`
	UpdatedAt string        `json:"updated_at"`
	Grants    []GrantRecord `json:"grants"`
}

// WorkspaceSettings 记录指定工作区目录的首选项配置 (如默认对手节点及关联节点列表)
type WorkspaceSettings struct {
	DefaultNode string   `json:"default_node,omitempty"`
	Nodes       []string `json:"nodes,omitempty"`
	UpdatedAt   string   `json:"updated_at,omitempty"`
}

// Settings 记录客户端首选项配置 (按工作区目录隔离)
type Settings struct {
	Workspaces map[string]WorkspaceSettings `json:"workspaces,omitempty"`
	UpdatedAt  string                       `json:"updated_at,omitempty"`
}

// Manager 统一管理 ~/.config/agents-management/ 下的全部小写配置文件
type Manager struct {
	configDir string
	mu        sync.RWMutex
}

// New 创建配置管理器实例 (延迟按需创建目录)
func New() (*Manager, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("unable to determine user home directory: %w", err)
	}

	dir := filepath.Join(homeDir, ".config", "agents-management")
	return &Manager{configDir: dir}, nil
}

// ensureDir 确保配置目录存在
func (m *Manager) ensureDir() error {
	return os.MkdirAll(m.configDir, 0755)
}

// nodesFilePath 获取 nodes.json 物理路径 (全小写)
func (m *Manager) nodesFilePath() string {
	return filepath.Join(m.configDir, "nodes.json")
}

// ledgerFilePath 获取 auth_ledger.json 物理路径 (全小写)
func (m *Manager) ledgerFilePath() string {
	return filepath.Join(m.configDir, "auth_ledger.json")
}

// LoadNodes 读取当前受控节点列表
func (m *Manager) LoadNodes() ([]ManagedNode, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	path := m.nodesFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return []ManagedNode{}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg NodesConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("corrupted %s: %w", path, err)
	}

	return cfg.Nodes, nil
}

// AddNode 向受控节点池添加节点 (幂等)
func (m *Manager) AddNode(nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	for _, n := range nodes {
		if n.Name == nodeName {
			return nil // 已存在，无需重复添加
		}
	}

	nodes = append(nodes, ManagedNode{
		Name:    nodeName,
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	})

	return m.saveNodesUnlocked(nodes)
}

// RemoveNode 从受控节点池移除节点
func (m *Manager) RemoveNode(nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	var updated []ManagedNode
	for _, n := range nodes {
		if n.Name != nodeName {
			updated = append(updated, n)
		}
	}

	return m.saveNodesUnlocked(updated)
}

// loadNodesUnlocked 内部免锁读取节点
func (m *Manager) loadNodesUnlocked() ([]ManagedNode, error) {
	path := m.nodesFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return []ManagedNode{}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg NodesConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return cfg.Nodes, nil
}

// saveNodesUnlocked 内部免锁保存节点
func (m *Manager) saveNodesUnlocked(nodes []ManagedNode) error {
	if err := m.ensureDir(); err != nil {
		return err
	}
	cfg := NodesConfig{Nodes: nodes}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.nodesFilePath(), data, 0644)
}

// LoadLedger 读取本地期望权限账本
func (m *Manager) LoadLedger() (*AuthLedger, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	path := m.ledgerFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return &AuthLedger{Version: 1, Grants: []GrantRecord{}}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var ledger AuthLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return nil, fmt.Errorf("corrupted %s: %w", path, err)
	}
	return &ledger, nil
}

// RecordGrant 记录单次授权条目至本地账本 (幂等)
func (m *Manager) RecordGrant(from, to, keyType, fingerprint string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ledger, err := m.loadLedgerUnlocked()
	if err != nil {
		return err
	}

	found := false
	now := time.Now().UTC().Format(time.RFC3339)
	for i, g := range ledger.Grants {
		if g.From == from && g.To == to {
			ledger.Grants[i].KeyType = keyType
			ledger.Grants[i].Fingerprint = fingerprint
			ledger.Grants[i].GrantedAt = now
			found = true
			break
		}
	}

	if !found {
		ledger.Grants = append(ledger.Grants, GrantRecord{
			From:        from,
			To:          to,
			KeyType:     keyType,
			Fingerprint: fingerprint,
			GrantedAt:   now,
		})
	}

	ledger.UpdatedAt = now
	return m.saveLedgerUnlocked(ledger)
}

// RemoveGrant 从本地账本移除授权条目
func (m *Manager) RemoveGrant(from, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ledger, err := m.loadLedgerUnlocked()
	if err != nil {
		return err
	}

	var updated []GrantRecord
	for _, g := range ledger.Grants {
		if !(g.From == from && g.To == to) {
			updated = append(updated, g)
		}
	}

	ledger.Grants = updated
	ledger.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveLedgerUnlocked(ledger)
}

func (m *Manager) loadLedgerUnlocked() (*AuthLedger, error) {
	path := m.ledgerFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return &AuthLedger{Version: 1, Grants: []GrantRecord{}}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var ledger AuthLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return nil, err
	}
	return &ledger, nil
}

func (m *Manager) saveLedgerUnlocked(ledger *AuthLedger) error {
	if err := m.ensureDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.ledgerFilePath(), data, 0644)
}

// settingsFilePath 获取 settings.json 物理路径 (全小写)
func (m *Manager) settingsFilePath() string {
	return filepath.Join(m.configDir, "settings.json")
}

// LoadSettings 读取客户端全局首选项
func (m *Manager) LoadSettings() (*Settings, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadSettingsUnlocked()
}

// GetWorkspaceSettings 获取指定工作区路径配置
func (m *Manager) GetWorkspaceSettings(workspaceRelPath string) (*WorkspaceSettings, error) {
	s, err := m.LoadSettings()
	if err != nil {
		return nil, err
	}
	if s.Workspaces != nil && workspaceRelPath != "" {
		if ws, ok := s.Workspaces[workspaceRelPath]; ok {
			return &ws, nil
		}
	}
	return &WorkspaceSettings{}, nil
}

// GetWorkspaceDefaultNode 获取指定工作区路径配置的默认对手节点 (未配置返回空字符串)
func (m *Manager) GetWorkspaceDefaultNode(workspaceRelPath string) (string, error) {
	s, err := m.LoadSettings()
	if err != nil {
		return "", err
	}
	if s.Workspaces != nil && workspaceRelPath != "" {
		if ws, ok := s.Workspaces[workspaceRelPath]; ok && ws.DefaultNode != "" {
			return ws.DefaultNode, nil
		}
	}
	return "", nil
}

// GetWorkspaceNodes 获取指定工作区路径配置的所有关联节点列表
func (m *Manager) GetWorkspaceNodes(workspaceRelPath string) ([]string, error) {
	s, err := m.LoadSettings()
	if err != nil {
		return nil, err
	}
	if s.Workspaces != nil && workspaceRelPath != "" {
		if ws, ok := s.Workspaces[workspaceRelPath]; ok {
			var result []string
			hasDefault := false
			for _, n := range ws.Nodes {
				result = append(result, n)
				if ws.DefaultNode != "" && n == ws.DefaultNode {
					hasDefault = true
				}
			}
			// 兜底保护：若 DefaultNode 存在但尚未在 Nodes 列表中，自动将其加入首位
			if ws.DefaultNode != "" && !hasDefault {
				result = append([]string{ws.DefaultNode}, result...)
			}
			return result, nil
		}
	}
	return []string{}, nil
}

// SetWorkspaceDefaultNode 为指定工作区目录设置默认对手节点
// 如果该节点尚未在关联节点列表 (Nodes) 中，自动将其添加
func (m *Manager) SetWorkspaceDefaultNode(workspaceRelPath, nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}
	if s.Workspaces == nil {
		s.Workspaces = make(map[string]WorkspaceSettings)
	}

	ws := s.Workspaces[workspaceRelPath]
	ws.DefaultNode = nodeName

	// 自动同步加入 Nodes 关联列表
	if nodeName != "" {
		exists := false
		for _, n := range ws.Nodes {
			if n == nodeName {
				exists = true
				break
			}
		}
		if !exists {
			ws.Nodes = append(ws.Nodes, nodeName)
		}
	}

	ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.Workspaces[workspaceRelPath] = ws
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveSettingsUnlocked(s)
}

// AddWorkspaceNode 为指定工作区目录添加关联节点 (幂等)
func (m *Manager) AddWorkspaceNode(workspaceRelPath, nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}
	if s.Workspaces == nil {
		s.Workspaces = make(map[string]WorkspaceSettings)
	}

	ws := s.Workspaces[workspaceRelPath]
	exists := false
	for _, n := range ws.Nodes {
		if n == nodeName {
			exists = true
			break
		}
	}

	if !exists {
		ws.Nodes = append(ws.Nodes, nodeName)
		ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		s.Workspaces[workspaceRelPath] = ws
		s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return m.saveSettingsUnlocked(s)
	}

	return nil
}

// RemoveWorkspaceNode 从指定工作区目录移除关联节点
// 若移除的节点恰好是当前的 DefaultNode，则一并清空 DefaultNode
func (m *Manager) RemoveWorkspaceNode(workspaceRelPath, nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}
	if s.Workspaces == nil {
		return nil
	}

	ws, ok := s.Workspaces[workspaceRelPath]
	if !ok {
		return nil
	}

	var updatedNodes []string
	for _, n := range ws.Nodes {
		if n != nodeName {
			updatedNodes = append(updatedNodes, n)
		}
	}
	ws.Nodes = updatedNodes

	if ws.DefaultNode == nodeName {
		ws.DefaultNode = ""
	}

	if ws.DefaultNode == "" && len(ws.Nodes) == 0 {
		delete(s.Workspaces, workspaceRelPath)
	} else {
		ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		s.Workspaces[workspaceRelPath] = ws
	}

	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveSettingsUnlocked(s)
}

// ClearWorkspaceDefaultNode 清除指定工作区目录的默认对手节点配置 (保留其他关联节点)
func (m *Manager) ClearWorkspaceDefaultNode(workspaceRelPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}
	if s.Workspaces != nil {
		if ws, ok := s.Workspaces[workspaceRelPath]; ok {
			ws.DefaultNode = ""
			if len(ws.Nodes) == 0 {
				delete(s.Workspaces, workspaceRelPath)
			} else {
				ws.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				s.Workspaces[workspaceRelPath] = ws
			}
		}
	}
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveSettingsUnlocked(s)
}

func (m *Manager) loadSettingsUnlocked() (*Settings, error) {
	path := m.settingsFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return &Settings{}, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("corrupted %s: %w", path, err)
	}

	// 自动数据迁移与一致性归一化：
	// 若工作区配置了 DefaultNode，但 Nodes 中尚未包含 DefaultNode，自动将其补齐到 Nodes 中首位，
	// 彻底杜绝从老版本升级后由于单独调用 AddWorkspaceNode 导致丢失已有 DefaultNode 关联的问题。
	if s.Workspaces != nil {
		for k, ws := range s.Workspaces {
			if ws.DefaultNode != "" {
				hasDefault := false
				for _, n := range ws.Nodes {
					if n == ws.DefaultNode {
						hasDefault = true
						break
					}
				}
				if !hasDefault {
					ws.Nodes = append([]string{ws.DefaultNode}, ws.Nodes...)
					s.Workspaces[k] = ws
				}
			}
		}
	}

	return &s, nil
}

func (m *Manager) saveSettingsUnlocked(s *Settings) error {
	if err := m.ensureDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.settingsFilePath(), data, 0644)
}
