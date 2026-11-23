package move

import (
	"fmt"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
)

// CheckAndReconcileRemote 检查远端节点是否仍停留在 move_history.json 中的历史路径上；
// 若当前路径在远端不存在而历史路径存在，则引导并补迁远端至 currentRel。
func CheckAndReconcileRemote(r *runner.Runner, cfg *config.Manager, node, currentRel string, autoYes bool) (bool, error) {
	if cfg == nil || node == "" || currentRel == "" {
		return false, nil
	}

	ancestors, err := cfg.FindHistoricalPathsFor(currentRel)
	if err != nil || len(ancestors) == 0 {
		return false, err
	}

	env, err := r.DetectNodeEnv(node)
	if err != nil {
		return false, nil
	}

	currWT := remoteWorkDir(env, currentRel)
	if remotePathExists(r, node, env.IsWindows, currWT) {
		return false, nil
	}

	for _, anc := range ancestors {
		oldWT := remoteWorkDir(env, anc.From)
		oldBare := remoteBareDir(env, anc.From)
		hasOldWT := remotePathExists(r, node, env.IsWindows, oldWT)
		hasOldBare := remotePathExists(r, node, env.IsWindows, oldBare)

		if !hasOldWT && !hasOldBare {
			continue
		}

		fmt.Printf("🕰️  Node %s still has this workspace at historical path %s (moved to %s on %s).\n",
			ui.Cyan(node), ui.Yellow(anc.From), ui.Green(currentRel), anc.MovedAt)

		if !autoYes && !confirmPrompt(fmt.Sprintf("Reconcile node %q (%s -> %s) now?", node, anc.From, currentRel)) {
			return false, fmt.Errorf("remote node %q is still at historical path %q; reconcile aborted by user", node, anc.From)
		}

		if err := ReconcileRemoteNode(r, env, node, anc.From, currentRel); err != nil {
			return false, err
		}
		fmt.Printf("✅ Reconciled node %s from %s to %s\n", ui.Cyan(node), anc.From, ui.Green(currentRel))
		return true, nil
	}

	return false, nil
}
