package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultFastMaxSize 高速网络节点默认单文件传输限额 (放宽至 300MB)
	DefaultFastMaxSize = "300M"
	// DefaultSlowMaxSize 低速网络节点默认单文件传输限额 (谨慎控制至 1MB)
	DefaultSlowMaxSize = "1M"
)

// ManagedNode 记录受控节点信息
type ManagedNode struct {
	Name      string `json:"name"`
	MaxSize   string `json:"max_size,omitempty"` // 单文件传输大小上限，如 "300M", "1M", "50M", "0" (未配置视为 "300M")
	AddedAt   string `json:"added_at"`
	OS        string `json:"os,omitempty"`          // 缓存的操作系统标识 (如 "darwin", "linux", "windows")
	GitShPath string `json:"git_sh_path,omitempty"` // Windows 环境下 Git sh.exe 路径
}

// GetMaxSize 返回节点的有效单文件大小限制，未配置时自动回退为 DefaultFastMaxSize ("300M")
func (n *ManagedNode) GetMaxSize() string {
	if n.MaxSize != "" {
		return n.MaxSize
	}
	return DefaultFastMaxSize
}

// ParseSizeToBytes 将字符串大小 (如 "300M", "1M", "50KB", "2G", "0", "unlimited") 解析为字节数
func ParseSizeToBytes(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 300 * 1024 * 1024, nil
	}
	if s == "0" || s == "NONE" || s == "UNLIMITED" || s == "OFF" {
		return 0, nil
	}

	var multiplier int64 = 1
	if strings.HasSuffix(s, "MB") || strings.HasSuffix(s, "M") {
		multiplier = 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "MB"), "M")
	} else if strings.HasSuffix(s, "KB") || strings.HasSuffix(s, "K") {
		multiplier = 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "KB"), "K")
	} else if strings.HasSuffix(s, "GB") || strings.HasSuffix(s, "G") {
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "GB"), "G")
	} else if strings.HasSuffix(s, "B") {
		s = strings.TrimSuffix(s, "B")
	}

	val, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid byte size format: %q", s)
	}
	if val < 0 {
		return 0, fmt.Errorf("byte size cannot be negative: %d", val)
	}
	return val * multiplier, nil
}

// ResolveSizePreset 解析用户输入的尺寸或预设别名 ("fast" -> "300M", "slow" -> "1M", "unlimited" -> "0")
func ResolveSizePreset(val string) (string, error) {
	trimmed := strings.TrimSpace(val)
	lower := strings.ToLower(trimmed)
	switch lower {
	case "fast":
		return DefaultFastMaxSize, nil
	case "slow":
		return DefaultSlowMaxSize, nil
	case "0", "none", "unlimited", "off":
		return "0", nil
	}

	// 校验自定义数值
	_, err := ParseSizeToBytes(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid size %q (examples: 'fast', 'slow', '1M', '50M', '300M', '0')", val)
	}
	return trimmed, nil
}

// FormatSpeedProfile 返回格式化的网络特征标签，例如 "⚡ fast (default)", "🐢 slow", "🔧 custom"
func FormatSpeedProfile(maxSize string) string {
	norm := strings.TrimSpace(maxSize)
	if norm == "" || strings.EqualFold(norm, DefaultFastMaxSize) || strings.EqualFold(norm, "300MB") {
		return "⚡ fast (default)"
	}
	if strings.EqualFold(norm, DefaultSlowMaxSize) || strings.EqualFold(norm, "1MB") {
		return "🐢 slow"
	}
	return "🔧 custom"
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
	DefaultNode     string   `json:"default_node,omitempty"`
	Nodes           []string `json:"nodes,omitempty"`
	FirstCommitHash string   `json:"first_commit_hash,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// OllamaConfig 保存本地 Ollama / LLM 联想检索配置
type OllamaConfig struct {
	URL           string `json:"url,omitempty"`
	Model         string `json:"model,omitempty"`
	Thinking      *bool  `json:"thinking,omitempty"`
	TimeoutSec    int    `json:"timeout_sec,omitempty"`
	FuzzyMaxTerms int    `json:"fuzzy_max_terms,omitempty"`
}

// EffectiveOllamaConfig 返回填充默认值与环境变量覆盖后的有效 Ollama 配置
type EffectiveOllamaConfig struct {
	URL           string
	Model         string
	Thinking      bool
	TimeoutSec    int
	FuzzyMaxTerms int
}

// ConfigItem 用于展示全局配置项的当前值与来源
type ConfigItem struct {
	Key       string
	Value     string
	IsDefault bool
}

// Settings 记录客户端首选项配置 (按工作区目录隔离 + 全局 LLM / Shelf 配置)
type Settings struct {
	Workspaces         map[string]WorkspaceSettings `json:"workspaces,omitempty"`
	Ollama             OllamaConfig                 `json:"ollama,omitempty"`
	ShelfRoot          string                       `json:"shelf_root,omitempty"`
	ShelfTreeThreshold int                          `json:"shelf_tree_threshold,omitempty"`
	UpdatedAt          string                       `json:"updated_at,omitempty"`
}

// Manager 统一管理 ~/.config/agents-management/ 下的全部小写配置文件
type Manager struct {
	configDir string
	mu        sync.RWMutex
}

// New 创建配置管理器实例 (延迟按需创建目录)
func New() (*Manager, error) {
	if envDir := strings.TrimSpace(os.Getenv("AM_CONFIG_DIR")); envDir != "" {
		return &Manager{configDir: filepath.Clean(envDir)}, nil
	}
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

// AddNode 向受控节点池添加节点 (幂等，默认赋予 300M 高速配置)
func (m *Manager) AddNode(nodeName string) error {
	return m.AddNodeWithMaxSize(nodeName, DefaultFastMaxSize)
}

// AddNodeWithMaxSize 向受控节点池添加节点并指定单文件传输上限
func (m *Manager) AddNodeWithMaxSize(nodeName, maxSize string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	if maxSize == "" {
		maxSize = DefaultFastMaxSize
	}
	resolved, err := ResolveSizePreset(maxSize)
	if err != nil {
		return err
	}

	for i, n := range nodes {
		if n.Name == nodeName {
			if maxSize != DefaultFastMaxSize && nodes[i].MaxSize != resolved {
				nodes[i].MaxSize = resolved
				return m.saveNodesUnlocked(nodes)
			}
			return nil // 已存在，无需重复添加
		}
	}

	nodes = append(nodes, ManagedNode{
		Name:    nodeName,
		MaxSize: resolved,
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	})

	return m.saveNodesUnlocked(nodes)
}

// SetNodeMaxSize 设置指定节点的单文件传输上限 (支持预设别名 "fast" -> "300M", "slow" -> "1M" 或具体数值如 "50M")
func (m *Manager) SetNodeMaxSize(nodeName, maxSize string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	resolved, err := ResolveSizePreset(maxSize)
	if err != nil {
		return err
	}

	found := false
	for i, n := range nodes {
		if n.Name == nodeName {
			nodes[i].MaxSize = resolved
			found = true
			break
		}
	}

	if !found {
		nodes = append(nodes, ManagedNode{
			Name:    nodeName,
			MaxSize: resolved,
			AddedAt: time.Now().UTC().Format(time.RFC3339),
		})
	}

	return m.saveNodesUnlocked(nodes)
}

// GetNodeMaxSize 获取指定节点的单文件传输上限 (未配置或未找到时默认返回 DefaultFastMaxSize "300M")
func (m *Manager) GetNodeMaxSize(nodeName string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return DefaultFastMaxSize
	}

	for _, n := range nodes {
		if n.Name == nodeName {
			return n.GetMaxSize()
		}
	}

	return DefaultFastMaxSize
}

// GetNodeEnv 从 nodes.json 读取已缓存的节点操作系统信息
func (m *Manager) GetNodeEnv(nodeName string) (osName string, gitShPath string, ok bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return "", "", false
	}
	for _, n := range nodes {
		if n.Name == nodeName && n.OS != "" {
			return n.OS, n.GitShPath, true
		}
	}
	return "", "", false
}

// SetNodeEnv 将探测到的节点操作系统信息写入 nodes.json（仅更新已登记的节点）
func (m *Manager) SetNodeEnv(nodeName, osName, gitShPath string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	updated := false
	for i := range nodes {
		if nodes[i].Name == nodeName {
			if nodes[i].OS == osName && nodes[i].GitShPath == gitShPath {
				return nil
			}
			nodes[i].OS = osName
			nodes[i].GitShPath = gitShPath
			updated = true
			break
		}
	}
	if !updated {
		return nil
	}
	return m.saveNodesUnlocked(nodes)
}

// ClearNodeEnv 清除 nodes.json 中指定节点的操作系统缓存
func (m *Manager) ClearNodeEnv(nodeName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	nodes, err := m.loadNodesUnlocked()
	if err != nil {
		return err
	}

	updated := false
	for i := range nodes {
		if nodes[i].Name == nodeName && (nodes[i].OS != "" || nodes[i].GitShPath != "") {
			nodes[i].OS = ""
			nodes[i].GitShPath = ""
			updated = true
			break
		}
	}
	if !updated {
		return nil
	}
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
	return writeFileAtomic(m.nodesFilePath(), data, 0644)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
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
	return writeFileAtomic(m.ledgerFilePath(), data, 0644)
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

// SetWorkspaceFirstCommitHash 记录工作区仓库的根提交指纹（若未变化则不写盘）
func (m *Manager) SetWorkspaceFirstCommitHash(workspaceRelPath, hash string) error {
	hash = strings.TrimSpace(hash)
	if workspaceRelPath == "" || hash == "" {
		return nil
	}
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
	if ws.FirstCommitHash == hash {
		return nil
	}
	ws.FirstCommitHash = hash
	ws.UpdatedAt = time.Now().Format(time.RFC3339)
	s.Workspaces[workspaceRelPath] = ws
	return m.saveSettingsUnlocked(s)
}

// FindWorkspacesByFirstCommitHash 查找具有相同根提交指纹的其他工作区相对路径
func (m *Manager) FindWorkspacesByFirstCommitHash(hash, excludeRel string) ([]string, error) {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return nil, err
	}
	var matches []string
	for rel, ws := range s.Workspaces {
		if rel != excludeRel && ws.FirstCommitHash == hash {
			matches = append(matches, rel)
		}
	}
	sort.Strings(matches)
	return matches, nil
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
	return writeFileAtomic(m.settingsFilePath(), data, 0644)
}

const (
	DefaultOllamaURL           = "http://127.0.0.1:11434"
	DefaultOllamaTimeoutSec    = 30
	DefaultFuzzyMaxTerms       = 8
)

// GetOllamaConfig 返回生效的 Ollama 配置（配置文件 + 默认值 + 环境变量覆盖）
func (m *Manager) GetOllamaConfig() (EffectiveOllamaConfig, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return EffectiveOllamaConfig{}, err
	}

	eff := EffectiveOllamaConfig{
		URL:           DefaultOllamaURL,
		Model:         strings.TrimSpace(s.Ollama.Model),
		Thinking:      false,
		TimeoutSec:    DefaultOllamaTimeoutSec,
		FuzzyMaxTerms: DefaultFuzzyMaxTerms,
	}
	if u := strings.TrimSpace(s.Ollama.URL); u != "" {
		eff.URL = strings.TrimRight(u, "/")
	}
	if s.Ollama.Thinking != nil {
		eff.Thinking = *s.Ollama.Thinking
	}
	if s.Ollama.TimeoutSec > 0 {
		eff.TimeoutSec = s.Ollama.TimeoutSec
	}
	if s.Ollama.FuzzyMaxTerms > 0 {
		eff.FuzzyMaxTerms = s.Ollama.FuzzyMaxTerms
	}

	if envURL := strings.TrimSpace(os.Getenv("AM_OLLAMA_URL")); envURL != "" {
		eff.URL = strings.TrimRight(envURL, "/")
	}
	if envModel := strings.TrimSpace(os.Getenv("AM_OLLAMA_MODEL")); envModel != "" {
		eff.Model = envModel
	}
	if envThink := strings.TrimSpace(os.Getenv("AM_OLLAMA_THINKING")); envThink != "" {
		if b, pErr := strconv.ParseBool(envThink); pErr == nil {
			eff.Thinking = b
		}
	}

	return eff, nil
}

const DefaultShelfTreeThreshold = 30

// GetShelfTreeThreshold 返回 shelf TUI 自动切换为树形结构的条目阈值（默认 30，支持 AM_SHELF_TREE_THRESHOLD 覆盖）
func (m *Manager) GetShelfTreeThreshold() int {
	if envVal := strings.TrimSpace(os.Getenv("AM_SHELF_TREE_THRESHOLD")); envVal != "" {
		if n, err := strconv.Atoi(envVal); err == nil && n > 0 {
			return n
		}
	}

	m.mu.RLock()
	s, err := m.loadSettingsUnlocked()
	m.mu.RUnlock()
	if err == nil && s.ShelfTreeThreshold > 0 {
		return s.ShelfTreeThreshold
	}
	return DefaultShelfTreeThreshold
}

// GetShelfRoot 返回生效的 Shelf 物理存储根目录（默认 ~/OneDrive/shelf，支持 AM_SHELF_ROOT 覆盖）
func (m *Manager) GetShelfRoot() (string, error) {
	if envRoot := strings.TrimSpace(os.Getenv("AM_SHELF_ROOT")); envRoot != "" {
		return expandHomePath(envRoot)
	}

	m.mu.RLock()
	s, err := m.loadSettingsUnlocked()
	m.mu.RUnlock()
	if err != nil {
		return "", err
	}

	raw := strings.TrimSpace(s.ShelfRoot)
	if raw == "" {
		raw = "~/OneDrive/shelf"
	}
	return expandHomePath(raw)
}

func expandHomePath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("unable to resolve home directory: %w", err)
		}
		if trimmed == "~" {
			return home, nil
		}
		return filepath.Clean(filepath.Join(home, trimmed[2:])), nil
	}
	return filepath.Clean(trimmed), nil
}

// GetConfigValue 读取指定配置键的当前生效值
func (m *Manager) GetConfigValue(key string) (string, bool, error) {
	eff, err := m.GetOllamaConfig()
	if err != nil {
		return "", false, err
	}
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ollama-url":
		return eff.URL, true, nil
	case "ollama-model":
		return eff.Model, true, nil
	case "ollama-thinking":
		return strconv.FormatBool(eff.Thinking), true, nil
	case "ollama-timeout":
		return strconv.Itoa(eff.TimeoutSec), true, nil
	case "fuzzy-max-terms":
		return strconv.Itoa(eff.FuzzyMaxTerms), true, nil
	case "shelf-root":
		root, sErr := m.GetShelfRoot()
		if sErr != nil {
			return "", false, sErr
		}
		return root, true, nil
	case "shelf-tree-threshold":
		return strconv.Itoa(m.GetShelfTreeThreshold()), true, nil
	default:
		return "", false, fmt.Errorf("unknown config key %q (valid keys: ollama-url, ollama-model, ollama-thinking, ollama-timeout, fuzzy-max-terms, shelf-root, shelf-tree-threshold)", key)
	}
}

// SetConfigValue 设置全局配置项并持久化至 settings.json
func (m *Manager) SetConfigValue(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}

	trimmedVal := strings.TrimSpace(value)
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ollama-url":
		if trimmedVal == "" {
			return fmt.Errorf("ollama-url cannot be empty")
		}
		s.Ollama.URL = strings.TrimRight(trimmedVal, "/")
	case "ollama-model":
		if trimmedVal == "" {
			return fmt.Errorf("ollama-model cannot be empty")
		}
		s.Ollama.Model = trimmedVal
	case "ollama-thinking":
		b, pErr := strconv.ParseBool(trimmedVal)
		if pErr != nil {
			return fmt.Errorf("invalid boolean for ollama-thinking: %q (expected true/false)", value)
		}
		s.Ollama.Thinking = &b
	case "ollama-timeout":
		n, pErr := strconv.Atoi(trimmedVal)
		if pErr != nil || n <= 0 {
			return fmt.Errorf("invalid integer for ollama-timeout: %q (expected positive seconds)", value)
		}
		s.Ollama.TimeoutSec = n
	case "fuzzy-max-terms":
		n, pErr := strconv.Atoi(trimmedVal)
		if pErr != nil || n <= 0 {
			return fmt.Errorf("invalid integer for fuzzy-max-terms: %q (expected positive integer)", value)
		}
		s.Ollama.FuzzyMaxTerms = n
	case "shelf-root":
		if trimmedVal == "" {
			return fmt.Errorf("shelf-root cannot be empty")
		}
		s.ShelfRoot = trimmedVal
	case "shelf-tree-threshold":
		n, pErr := strconv.Atoi(trimmedVal)
		if pErr != nil || n <= 0 {
			return fmt.Errorf("invalid integer for shelf-tree-threshold: %q (expected positive integer)", value)
		}
		s.ShelfTreeThreshold = n
	default:
		return fmt.Errorf("unknown config key %q (valid keys: ollama-url, ollama-model, ollama-thinking, ollama-timeout, fuzzy-max-terms, shelf-root, shelf-tree-threshold)", key)
	}

	s.UpdatedAt = time.Now().Format(time.RFC3339)
	return m.saveSettingsUnlocked(s)
}

// UnsetConfigValue 重置指定全局配置项为默认值
func (m *Manager) UnsetConfigValue(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, err := m.loadSettingsUnlocked()
	if err != nil {
		return err
	}

	switch strings.ToLower(strings.TrimSpace(key)) {
	case "ollama-url":
		s.Ollama.URL = ""
	case "ollama-model":
		s.Ollama.Model = ""
	case "ollama-thinking":
		s.Ollama.Thinking = nil
	case "ollama-timeout":
		s.Ollama.TimeoutSec = 0
	case "fuzzy-max-terms":
		s.Ollama.FuzzyMaxTerms = 0
	case "shelf-root":
		s.ShelfRoot = ""
	case "shelf-tree-threshold":
		s.ShelfTreeThreshold = 0
	default:
		return fmt.Errorf("unknown config key %q (valid keys: ollama-url, ollama-model, ollama-thinking, ollama-timeout, fuzzy-max-terms, shelf-root, shelf-tree-threshold)", key)
	}

	s.UpdatedAt = time.Now().Format(time.RFC3339)
	return m.saveSettingsUnlocked(s)
}

// ListConfig 返回所有支持的配置项及其当前值和是否为默认状态
func (m *Manager) ListConfig() ([]ConfigItem, error) {
	m.mu.RLock()
	s, err := m.loadSettingsUnlocked()
	m.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	eff, err := m.GetOllamaConfig()
	if err != nil {
		return nil, err
	}

	modelDisplay := eff.Model
	if modelDisplay == "" {
		modelDisplay = "(not set)"
	}

	shelfRoot, err := m.GetShelfRoot()
	if err != nil {
		return nil, err
	}

	return []ConfigItem{
		{Key: "ollama-url", Value: eff.URL, IsDefault: s.Ollama.URL == "" && os.Getenv("AM_OLLAMA_URL") == ""},
		{Key: "ollama-model", Value: modelDisplay, IsDefault: eff.Model == ""},
		{Key: "ollama-thinking", Value: strconv.FormatBool(eff.Thinking), IsDefault: s.Ollama.Thinking == nil && os.Getenv("AM_OLLAMA_THINKING") == ""},
		{Key: "ollama-timeout", Value: strconv.Itoa(eff.TimeoutSec) + "s", IsDefault: s.Ollama.TimeoutSec <= 0},
		{Key: "fuzzy-max-terms", Value: strconv.Itoa(eff.FuzzyMaxTerms), IsDefault: s.Ollama.FuzzyMaxTerms <= 0},
		{Key: "shelf-root", Value: shelfRoot, IsDefault: s.ShelfRoot == "" && os.Getenv("AM_SHELF_ROOT") == ""},
		{Key: "shelf-tree-threshold", Value: strconv.Itoa(m.GetShelfTreeThreshold()), IsDefault: s.ShelfTreeThreshold <= 0 && os.Getenv("AM_SHELF_TREE_THRESHOLD") == ""},
	}, nil
}
