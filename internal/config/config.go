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
	// DefaultFastMaxSize allows up to 300 MB per file on fast nodes.
	DefaultFastMaxSize = "300M"
	// DefaultSlowMaxSize limits slow nodes to 1 MB per file.
	DefaultSlowMaxSize = "1M"
)

// ManagedNode describes a managed node.
type ManagedNode struct {
	Name      string `json:"name"`
	MaxSize   string `json:"max_size,omitempty"` // Per-file transfer limit, such as "300M", "1M", "50M", or "0"; defaults to "300M".
	AddedAt   string `json:"added_at"`
	OS        string `json:"os,omitempty"`          // Cached OS identifier, such as "darwin", "linux", or "windows".
	GitShPath string `json:"git_sh_path,omitempty"` // Path to Git's sh.exe on Windows.
}

// GetMaxSize returns the effective per-file limit, falling back to DefaultFastMaxSize.
func (n *ManagedNode) GetMaxSize() string {
	if n.MaxSize != "" {
		return n.MaxSize
	}
	return DefaultFastMaxSize
}

// ParseSizeToBytes parses sizes such as "300M", "50KB", "2G", "0", or "unlimited".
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

// ResolveSizePreset resolves named presets or explicit sizes to transfer limits.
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

	// Validate a custom size.
	_, err := ParseSizeToBytes(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid size %q (examples: 'fast', 'slow', '1M', '50M', '300M', '0')", val)
	}
	return trimmed, nil
}

// FormatSpeedProfile formats the fast, slow, or custom network-profile label.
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

// NodesConfig represents nodes.json.
type NodesConfig struct {
	Nodes []ManagedNode `json:"nodes"`
}

// GrantRecord describes one authorization entry in the local ledger.
type GrantRecord struct {
	From        string `json:"from"`
	To          string `json:"to"`
	KeyType     string `json:"key_type,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	GrantedAt   string `json:"granted_at"`
}

// AuthLedger represents auth_ledger.json.
type AuthLedger struct {
	Version   int           `json:"version"`
	UpdatedAt string        `json:"updated_at"`
	Grants    []GrantRecord `json:"grants"`
}

// WorkspaceSettings contains a workspace's default node and associated nodes.
type WorkspaceSettings struct {
	DefaultNode     string   `json:"default_node,omitempty"`
	Nodes           []string `json:"nodes,omitempty"`
	FirstCommitHash string   `json:"first_commit_hash,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// OllamaConfig configures Ollama query expansion for session search.
type OllamaConfig struct {
	URL           string `json:"url,omitempty"`
	Model         string `json:"model,omitempty"`
	Thinking      *bool  `json:"thinking,omitempty"`
	TimeoutSec    int    `json:"timeout_sec,omitempty"`
	FuzzyMaxTerms int    `json:"fuzzy_max_terms,omitempty"`
}

// EffectiveOllamaConfig contains settings after defaults and environment overrides.
type EffectiveOllamaConfig struct {
	URL           string
	Model         string
	Thinking      bool
	TimeoutSec    int
	FuzzyMaxTerms int
}

// ConfigItem describes a global setting's effective value and source.
type ConfigItem struct {
	Key       string
	Value     string
	IsDefault bool
}

// Settings contains workspace preferences and global Ollama and shelf settings.
type Settings struct {
	Workspaces         map[string]WorkspaceSettings `json:"workspaces,omitempty"`
	Ollama             OllamaConfig                 `json:"ollama,omitempty"`
	ShelfRoot          string                       `json:"shelf_root,omitempty"`
	ShelfTreeThreshold int                          `json:"shelf_tree_threshold,omitempty"`
	UpdatedAt          string                       `json:"updated_at,omitempty"`
}

// Manager manages the configuration files under ~/.config/agents-management.
type Manager struct {
	configDir string
	mu        sync.RWMutex
}

// New creates a configuration manager, creating directories only when needed.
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

// ensureDir ensures the configuration directory exists.
func (m *Manager) ensureDir() error {
	return os.MkdirAll(m.configDir, 0755)
}

// nodesFilePath returns the path to nodes.json.
func (m *Manager) nodesFilePath() string {
	return filepath.Join(m.configDir, "nodes.json")
}

// ledgerFilePath returns the path to auth_ledger.json.
func (m *Manager) ledgerFilePath() string {
	return filepath.Join(m.configDir, "auth_ledger.json")
}

// LoadNodes reads the managed-node inventory.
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

// AddNode idempotently registers a node with the default fast transfer limit.
func (m *Manager) AddNode(nodeName string) error {
	return m.AddNodeWithMaxSize(nodeName, DefaultFastMaxSize)
}

// AddNodeWithMaxSize registers a node with a specified per-file transfer limit.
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
			return nil // The node is already registered; do not add it again.
		}
	}

	nodes = append(nodes, ManagedNode{
		Name:    nodeName,
		MaxSize: resolved,
		AddedAt: time.Now().UTC().Format(time.RFC3339),
	})

	return m.saveNodesUnlocked(nodes)
}

// SetNodeMaxSize sets a node's transfer limit using a preset or explicit size.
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

// GetNodeMaxSize returns the node limit, defaulting to DefaultFastMaxSize if absent.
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

// GetNodeEnv reads cached node OS information from nodes.json.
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

// SetNodeEnv saves detected OS information for registered nodes only.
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

// ClearNodeEnv clears a node's cached OS information in nodes.json.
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

// RemoveNode unregisters a managed node.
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

// loadNodesUnlocked reads nodes without acquiring the manager lock.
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

// saveNodesUnlocked saves nodes without acquiring the manager lock.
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

// LoadLedger reads the expected local authorization ledger.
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

// RecordGrant idempotently records an authorization in the local ledger.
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

// RemoveGrant removes an authorization from the local ledger.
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

// settingsFilePath returns the path to settings.json.
func (m *Manager) settingsFilePath() string {
	return filepath.Join(m.configDir, "settings.json")
}

// LoadSettings reads global client preferences.
func (m *Manager) LoadSettings() (*Settings, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.loadSettingsUnlocked()
}

// GetWorkspaceSettings reads settings for a workspace path.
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

// GetWorkspaceDefaultNode returns the workspace default, or an empty string if unset.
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

// GetWorkspaceNodes returns all nodes associated with a workspace.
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
			// If DefaultNode is absent from Nodes, insert it first as a compatibility fallback.
			if ws.DefaultNode != "" && !hasDefault {
				result = append([]string{ws.DefaultNode}, result...)
			}
			return result, nil
		}
	}
	return []string{}, nil
}

// SetWorkspaceFirstCommitHash records the root-commit fingerprint only when it changes.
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

// FindWorkspacesByFirstCommitHash finds other workspace paths with the same fingerprint.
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

// SetWorkspaceDefaultNode sets the default counterpart node for a workspace.
// Also associate the node if it is not already in Nodes.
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

	// Keep the associated Nodes list in sync.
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

// AddWorkspaceNode idempotently associates a node with a workspace.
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

// RemoveWorkspaceNode removes a workspace node association.
// Also clear DefaultNode when removing the current default.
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

// ClearWorkspaceDefaultNode clears the default while retaining associated nodes.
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

	// Migrate and normalize legacy settings automatically:
	// If DefaultNode is missing from Nodes, insert it at the start of Nodes.
	// This prevents AddWorkspaceNode from losing the legacy default-node association.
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

// GetOllamaConfig combines saved settings, defaults, and environment overrides.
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

// GetShelfTreeThreshold returns the tree-view threshold, defaulting to 30 with an environment override.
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

// GetShelfRoot resolves the shelf root, defaulting to ~/OneDrive/shelf with an environment override.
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

// GetConfigValue returns the effective value for a configuration key.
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

// SetConfigValue saves a global setting in settings.json.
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

// UnsetConfigValue resets a global setting to its default.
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

// ListConfig lists supported settings, effective values, and default-state indicators.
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
