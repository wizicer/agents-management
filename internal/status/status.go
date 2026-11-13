package status

import (
	"encoding/json"
	"fmt"
	"strings"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// StatusOptions 保存 status 命令的执行配置
type StatusOptions struct {
	TargetNode string // 显式指定的目标节点 (为空则优先读取配置的默认对手节点)
	AllNodes   bool   // 是否扫描比对所有托管节点
	JSON       bool   // JSON 格式化输出
}

// NodeStatusReport 单个节点的跨机状态聚合报告
type NodeStatusReport struct {
	Node            string                     `json:"node"`
	IsDefaultNode   bool                       `json:"is_default_node"`
	RemotePath      string                     `json:"remote_path"`
	RemoteOS        string                     `json:"remote_os"`
	Online          bool                       `json:"online"`
	WorkspaceExists bool                       `json:"workspace_exists"`
	ErrorMessage    string                     `json:"error_message,omitempty"`
	LocalBranch     string                     `json:"local_branch"`
	RemoteBranch    string                     `json:"remote_branch,omitempty"`
	LocalHead       string                     `json:"local_head"`
	RemoteHead      string                     `json:"remote_head,omitempty"`
	UpstreamState   string                     `json:"upstream_state"` // "in_sync", "ahead", "behind", "diverged", "workspace_missing", "unreachable"
	AheadCount      int                        `json:"ahead_count,omitempty"`
	BehindCount     int                        `json:"behind_count,omitempty"`
	RelationSummary string                     `json:"relation_summary"`
	LocalDirty      bool                       `json:"local_dirty"`
	LocalUntracked  int                        `json:"local_untracked"`
	RemoteDirty     bool                       `json:"remote_dirty"`
	RemoteUntracked int                        `json:"remote_untracked"`
	AuthTrust       string                     `json:"auth_trust"` // "active", "not_registered", "unreachable"
	Suggestion      string                     `json:"suggestion"`
	RawComparison   *compare.NodeCompareResult `json:"raw_comparison,omitempty"`
}

// StatusManager 提供工作区分布式上下游关系与状态汇总
type StatusManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
	Cfg    *config.Manager
}

// New 创建 StatusManager 实例
func New(r *runner.Runner, ws *workspace.Info, cfg *config.Manager) *StatusManager {
	return &StatusManager{
		Runner: r,
		WS:     ws,
		Cfg:    cfg,
	}
}

// Inspect 执行工作区与远端关系及上下游状态的探测与报告
func (m *StatusManager) Inspect(opts StatusOptions) error {
	defaultNode, _ := m.Cfg.GetDefaultNode()
	var targetNodes []string

	if opts.AllNodes {
		nodes, err := m.Cfg.LoadNodes()
		if err != nil {
			return fmt.Errorf("failed to load managed nodes: %w", err)
		}
		if len(nodes) == 0 {
			return fmt.Errorf("no managed nodes registered yet (use 'am node add <node>' or 'am config node <node>')")
		}
		for _, n := range nodes {
			targetNodes = append(targetNodes, n.Name)
		}
	} else if opts.TargetNode != "" {
		targetNodes = append(targetNodes, opts.TargetNode)
	} else if defaultNode != "" {
		targetNodes = append(targetNodes, defaultNode)
	} else {
		// 未指定节点且未配置默认节点：检查托管节点池
		nodes, _ := m.Cfg.LoadNodes()
		if len(nodes) == 1 {
			targetNodes = append(targetNodes, nodes[0].Name)
		} else if len(nodes) > 1 {
			var names []string
			for _, n := range nodes {
				names = append(names, n.Name)
			}
			return fmt.Errorf("no target node specified and no default node configured.\n(Configured nodes: %s. Use 'am config node <node>' to set default, or specify 'am status <node>' or 'am status --all')", strings.Join(names, ", "))
		} else {
			return fmt.Errorf("no remote node configured. Use 'am config node <node>' or 'am node add <node>' to configure your counterpart node")
		}
	}

	comparator := compare.New(m.Runner, m.WS, m.Cfg)
	ledger, _ := m.Cfg.LoadLedger()

	var reports []*NodeStatusReport
	for _, node := range targetNodes {
		report := m.inspectSingleNode(node, node == defaultNode, comparator, ledger)
		reports = append(reports, report)
	}

	if opts.JSON {
		data, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	m.printDashboard(reports, defaultNode)
	return nil
}

func (m *StatusManager) inspectSingleNode(node string, isDefault bool, comp *compare.Comparator, ledger *config.AuthLedger) *NodeStatusReport {
	cmpRes := comp.CompareNode(node)

	report := &NodeStatusReport{
		Node:          node,
		IsDefaultNode: isDefault,
		RemotePath:    cmpRes.RemotePath,
		RemoteOS:      cmpRes.RemoteOS,
		LocalBranch:   m.WS.Branch,
		RawComparison: cmpRes,
	}

	// 检查账本授权记录
	hasLedgerRecord := false
	if ledger != nil {
		for _, g := range ledger.Grants {
			if g.From == node || g.To == node {
				hasLedgerRecord = true
				break
			}
		}
	}
	if hasLedgerRecord {
		report.AuthTrust = "registered in local ledger"
	} else {
		report.AuthTrust = "not recorded in ledger"
	}

	if cmpRes.ErrorMessage != "" {
		report.Online = false
		report.UpstreamState = "unreachable"
		report.ErrorMessage = cmpRes.ErrorMessage
		report.RelationSummary = "Node unreachable via SSH"
		report.Suggestion = fmt.Sprintf("Check SSH connection to %q and verify hostname configuration in ~/.ssh/config", node)
		return report
	}

	report.Online = true
	report.WorkspaceExists = cmpRes.WorkspaceExists

	if !cmpRes.WorkspaceExists {
		report.UpstreamState = "workspace_missing"
		report.RelationSummary = "Remote workspace not initialized"
		report.Suggestion = fmt.Sprintf("Run 'am push %s' to initialize and clone workspace on remote node", node)
		return report
	}

	if cmpRes.Git != nil {
		report.LocalHead = cmpRes.Git.Local.HeadCommitShort
		report.RemoteHead = cmpRes.Git.Remote.HeadCommitShort
		report.RemoteBranch = cmpRes.Git.Remote.Branch
		report.LocalDirty = !cmpRes.Git.Local.IsClean
		report.RemoteDirty = !cmpRes.Git.Remote.IsClean
		report.AheadCount = cmpRes.Git.AheadCount
		report.BehindCount = cmpRes.Git.BehindCount
		report.UpstreamState = cmpRes.Git.CommitStatus
		report.RelationSummary = cmpRes.Git.Summary

		// 生成行动建议
		switch cmpRes.Git.CommitStatus {
		case "in_sync":
			if report.RemoteDirty {
				report.Suggestion = fmt.Sprintf("Commits are in sync, but remote workspace has uncommitted changes.")
			} else if report.LocalDirty {
				report.Suggestion = "Commits are in sync. Local workspace has uncommitted changes."
			} else {
				report.Suggestion = fmt.Sprintf("Everything up to date with %s.", node)
			}
		case "ahead":
			report.Suggestion = fmt.Sprintf("Local is ahead by %d commit(s). Run 'am push' (or 'am push %s') to sync to remote.", cmpRes.Git.AheadCount, node)
		case "behind":
			report.Suggestion = fmt.Sprintf("Remote is ahead by %d commit(s). Run 'am pull' (or 'am pull %s') to update local workspace.", cmpRes.Git.BehindCount, node)
		case "diverged":
			report.Suggestion = fmt.Sprintf("Branches have diverged! Check differences via 'am compare %s' before pulling or pushing.", node)
		default:
			report.Suggestion = cmpRes.Git.Summary
		}
	}

	if cmpRes.Untracked != nil {
		report.LocalUntracked = cmpRes.Untracked.LocalOnlyCount
		report.RemoteUntracked = cmpRes.Untracked.RemoteOnlyCount
	}

	return report
}

func (m *StatusManager) printDashboard(reports []*NodeStatusReport, defaultNode string) {
	fmt.Println(strings.Repeat("=", 80))
	fmt.Println("📊 Agents Management Status Dashboard")
	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("📁 Local Workspace:  %s\n", m.WS.RepoRoot)
	fmt.Printf("🌿 Local Git Branch:  %s\n", m.WS.Branch)
	if defaultNode != "" {
		fmt.Printf("🎯 Default Node:     %s (configured via 'am config node')\n", defaultNode)
	} else {
		fmt.Printf("🎯 Default Node:     (not set, configure with 'am config node <name>')\n")
	}
	fmt.Println()

	for idx, r := range reports {
		nodeLabel := r.Node
		if r.IsDefaultNode {
			nodeLabel += " [Default Counterpart]"
		}

		fmt.Printf("--------------------------------------------------------------------------------\n")
		fmt.Printf("🖥️  Remote Target: %s\n", nodeLabel)
		fmt.Printf("--------------------------------------------------------------------------------\n")

		if !r.Online {
			fmt.Printf("   📶 Connection:    ❌ OFFLINE / UNREACHABLE\n")
			fmt.Printf("   ⚠️  Error:         %s\n", r.ErrorMessage)
			fmt.Printf("   💡 Suggestion:    %s\n\n", r.Suggestion)
			continue
		}

		fmt.Printf("   📶 Connection:    ✅ Online (%s)\n", r.RemoteOS)
		fmt.Printf("   🌐 Remote Path:   %s\n", r.RemotePath)

		if !r.WorkspaceExists {
			fmt.Printf("   📂 Workspace:     ⚠️  Not Created Yet\n")
			fmt.Printf("   💡 Suggestion:    %s\n\n", r.Suggestion)
			continue
		}

		// Git 上下游状态
		stateIcon := "✅"
		stateText := "In Sync"
		switch r.UpstreamState {
		case "ahead":
			stateIcon = "⬆️ "
			stateText = fmt.Sprintf("Local Ahead (+%d commits)", r.AheadCount)
		case "behind":
			stateIcon = "⬇️ "
			stateText = fmt.Sprintf("Local Behind (-%d commits)", r.BehindCount)
		case "diverged":
			stateIcon = "🔀"
			stateText = "Diverged (Both sides have new commits)"
		case "in_sync":
			stateIcon = "✅"
			stateText = "In Sync"
		}

		fmt.Printf("   🌿 Upstream Git:  %s %s\n", stateIcon, stateText)
		if r.RemoteHead != "" {
			fmt.Printf("      - Local HEAD:  %s\n", r.LocalHead)
			fmt.Printf("      - Remote HEAD: %s (branch: %s)\n", r.RemoteHead, r.RemoteBranch)
		}

		// 工作区变动
		localStatus := "Clean"
		if r.LocalDirty {
			localStatus = "⚠️  Has uncommitted changes"
		}
		remoteStatus := "Clean"
		if r.RemoteDirty {
			remoteStatus = "⚠️  Has uncommitted changes"
		}

		fmt.Printf("   📝 Working Tree:  Local: %s | Remote: %s\n", localStatus, remoteStatus)
		if r.LocalUntracked > 0 || r.RemoteUntracked > 0 {
			fmt.Printf("   📦 Untracked:     Local: %d file(s) | Remote: %d file(s)\n", r.LocalUntracked, r.RemoteUntracked)
		}

		// 信任账本
		fmt.Printf("   🔑 Trust Ledger:  %s\n", r.AuthTrust)

		// 智能建议
		fmt.Printf("   💡 Action:        %s\n", r.Suggestion)
		if idx < len(reports)-1 {
			fmt.Println()
		}
	}
	fmt.Println()
}
