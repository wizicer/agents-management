package move

import (
	"fmt"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/ui"
)

// CheckAndReconcileRemote checks whether a remote workspace remains at a recorded historical path.
// If the current path is absent but a historical path exists, guide and perform reconciliation.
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
	currBare := remoteBareDir(env, currentRel)

	for _, anc := range ancestors {
		oldWT := remoteWorkDir(env, anc.From)
		oldBare := remoteBareDir(env, anc.From)
		probe, pErr := probeRemotePaths(r, node, env.IsWindows, oldWT, currWT, oldBare, currBare)
		if pErr != nil {
			return false, nil
		}
		if probe.hasNewWT {
			return false, nil
		}
		if !probe.hasOldWT && !probe.hasOldBare {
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
