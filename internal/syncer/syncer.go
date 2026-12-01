package syncer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// PushOptions configures push operations.
type PushOptions struct {
	Branch     string
	NoCheckout bool
	Force      bool
}

// PullOptions configures pull operations.
type PullOptions struct {
	Branch string
	Rebase bool
	Force  bool
}

// Syncer coordinates incremental Git pushes and pulls.
type Syncer struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New creates a Syncer.
func New(r *runner.Runner, ws *workspace.Info) *Syncer {
	return &Syncer{
		Runner: r,
		WS:     ws,
	}
}

// Push sends committed changes to a remote node with POSIX and Windows support.
func (s *Syncer) Push(node string, opts PushOptions) error {
	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	cleanupSSH := s.Runner.EnsureControlMaster(node)
	defer cleanupSSH()

	// 1. Detect the remote operating system.
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	var pushErr error
	if env.IsWindows {
		pushErr = s.pushWindows(node, branch, opts, env)
	} else {
		pushErr = s.pushPOSIX(node, branch, opts)
	}
	if pushErr != nil {
		if newEnv, rErr := s.Runner.RefreshNodeEnv(node); rErr == nil && newEnv.IsWindows != env.IsWindows {
			if newEnv.IsWindows {
				return s.pushWindows(node, branch, opts, newEnv)
			}
			return s.pushPOSIX(node, branch, opts)
		}
	}
	return pushErr
}

// pushWindows handles Windows nodes using the standard Windows Works root.
func (s *Syncer) pushWindows(node, branch string, opts PushOptions, env *runner.NodeEnv) error {
	relPath := s.WS.RelPath
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", relPath)
	psWorkDir := fmt.Sprintf("C:/Works/%s", relPath)

	// 1. Check whether the remote bare repository exists.
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path %s\"", psBarePath)
	res, _ := s.Runner.RunSSH(node, checkBareCmd)
	if !strings.EqualFold(strings.TrimSpace(res.Stdout), "True") {
		if !s.Runner.Quiet {
			fmt.Printf("📦 Initializing remote bare repository on Windows node %s at %s...\n", node, psBarePath)
		}
		initBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path %s; git init --bare %s\"", psBarePath, psBarePath)
		if _, initErr := s.Runner.RunSSH(node, initBareCmd); initErr != nil {
			return fmt.Errorf("failed to initialize bare repo on Windows node: %w", initErr)
		}
	}

	// 2. Push into the remote bare repository using the Windows path and Git shell wrapper.
	remoteURL := fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, relPath)
	receivePackArg := fmt.Sprintf("--receive-pack=\"%s\" -c 'git-receive-pack \"$@\"' --", env.GitShPath)

	pushArgs := []string{"push", receivePackArg, remoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s (Windows: %s)...\n", branch, node, psBarePath)
	}

	pushRes, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...)
	if pushErr != nil {
		return fmt.Errorf("git push to Windows node %s failed: %w", node, pushErr)
	}
	isPushUpToDate := strings.Contains(pushRes.Stdout, "Everything up-to-date") || strings.Contains(pushRes.Stderr, "Everything up-to-date")

	if opts.NoCheckout {
		if !s.Runner.Quiet {
			fmt.Println("ℹ️  --no-checkout specified: skipped remote workspace update.")
		}
		return nil
	}

	// 3. Check whether the remote workspace exists.
	checkWorkDirCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path %s\"", psWorkDir)
	resWorkDir, _ := s.Runner.RunSSH(node, checkWorkDirCmd)
	if !strings.EqualFold(strings.TrimSpace(resWorkDir.Stdout), "True") {
		// Cold-start clone when the remote workspace does not exist.
		if !s.Runner.Quiet {
			fmt.Printf("📂 Remote workspace not found. Automatically cloning to %s on %s...\n", psWorkDir, node)
		}
		cloneCmd := fmt.Sprintf("powershell -NoProfile -Command \"New-Item -ItemType Directory -Force -Path (Split-Path %s); git clone -b %s %s %s; if ($LASTEXITCODE -eq 0) { git -C %s remote remove origin }\"", psWorkDir, branch, psBarePath, psWorkDir, psWorkDir)
		if _, cloneErr := s.Runner.RunSSH(node, cloneCmd); cloneErr != nil {
			return fmt.Errorf("failed to clone remote workspace on Windows node: %w", cloneErr)
		}
		// Ensure the origin remote has been removed completely.
		_, _ = s.Runner.RunSSH(node, fmt.Sprintf("powershell -NoProfile -Command \"git -C %s remote remove origin\"", psWorkDir))
		if !s.Runner.Quiet {
			fmt.Printf("✅ Remote workspace successfully cloned on %s at %s.\n", node, psWorkDir)
		}
		return nil
	}

	// 4. Fast-forward the existing remote workspace from its bare repository.
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote workspace at %s...\n", psWorkDir)
	}

	pullRemoteCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd %s; git checkout %s; git pull --ff-only %s %s\"", psWorkDir, branch, psBarePath, branch)
	pullRes, pullErr := s.Runner.RunSSH(node, pullRemoteCmd)
	if pullErr != nil {
		fmt.Printf("\n⚠️  Remote workspace update at %s on %s skipped due to conflict:\n%s\n", psWorkDir, node, pullRes.Stderr)
		fmt.Println("💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Git aborted fast-forward to prevent overwriting conflicting local work.")
		return nil
	}

	if !s.Runner.Quiet {
		isWorkspaceUpToDate := strings.Contains(pullRes.Stdout, "Already up to date.")
		if isPushUpToDate && isWorkspaceUpToDate {
			fmt.Printf("✨ Remote workspace on Windows node %s is already up to date (no new commits to push).\n", node)
		} else {
			fmt.Printf("✅ Successfully synchronized workspace to %s on Windows node %s.\n", psWorkDir, node)
		}
	}
	return nil
}

// pushPOSIX handles Linux and macOS target nodes.
func (s *Syncer) pushPOSIX(node, branch string, opts PushOptions) error {
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	// 1. Check for and initialize the remote bare repository in one SSH call.
	ensureBareCmd := fmt.Sprintf("if [ ! -d %s ]; then echo '__AM_BARE_INIT__'; mkdir -p %s && git init --bare %s; fi", remoteBare, remoteBare, remoteBare)
	bareRes, bareErr := s.Runner.RunSSH(node, ensureBareCmd)
	if bareErr != nil {
		return fmt.Errorf("failed to initialize bare repo on %s: %w", node, bareErr)
	}
	if strings.Contains(bareRes.Stdout, "__AM_BARE_INIT__") && !s.Runner.Quiet {
		fmt.Printf("📦 Initialized remote bare repository on %s at %s.\n", node, remoteBare)
	}

	// 2. Push local history into the remote bare repository.
	remoteURL := fmt.Sprintf("%s:%s", node, remoteBare)
	pushArgs := []string{"push", remoteURL, fmt.Sprintf("%s:%s", branch, branch)}
	if opts.Force {
		pushArgs = append(pushArgs, "--force")
	}

	if !s.Runner.Quiet {
		fmt.Printf("🚀 Pushing commits on branch %q to %s (%s)...\n", branch, node, remoteBare)
	}

	pushRes, pushErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", pushArgs...)
	if pushErr != nil {
		return fmt.Errorf("git push to %s failed: %w", node, pushErr)
	}
	isPushUpToDate := strings.Contains(pushRes.Stdout, "Everything up-to-date") || strings.Contains(pushRes.Stderr, "Everything up-to-date")

	if opts.NoCheckout {
		if !s.Runner.Quiet {
			fmt.Println("ℹ️  --no-checkout specified: skipped remote workspace update.")
		}
		return nil
	}

	// 3. Clone or fast-forward the remote workspace in one SSH call.
	if !s.Runner.Quiet {
		fmt.Printf("🔄 Updating remote workspace at %s...\n", remoteWorkDir)
	}
	updateOrCloneCmd := fmt.Sprintf(
		"if [ -d %s ]; then cd %s && git checkout %s && git pull --ff-only %s %s; else echo '__AM_CLONE__'; mkdir -p \"$(dirname %s)\" && git clone -b %s %s %s && (git -C %s remote remove origin || true); fi",
		remoteWorkDir, remoteWorkDir, branch, remoteBare, branch,
		remoteWorkDir, branch, remoteBare, remoteWorkDir, remoteWorkDir,
	)
	pullRes, pullErr := s.Runner.RunSSH(node, updateOrCloneCmd)
	isCloned := strings.Contains(pullRes.Stdout, "__AM_CLONE__")
	if pullErr != nil {
		if isCloned {
			return fmt.Errorf("failed to clone remote workspace: %w", pullErr)
		}
		fmt.Printf("\n⚠️  Remote workspace update at %s on %s skipped due to conflict:\n%s\n", remoteWorkDir, node, pullRes.Stderr)
		fmt.Println("💡 Notice: Latest commits are safely stored in remote bare repo.")
		fmt.Println("   Git aborted fast-forward to prevent overwriting conflicting local work.")
		return nil
	}

	if !s.Runner.Quiet {
		if isCloned {
			fmt.Printf("✅ Remote workspace successfully cloned to %s on %s.\n", remoteWorkDir, node)
		} else {
			isWorkspaceUpToDate := strings.Contains(pullRes.Stdout, "Already up to date.")
			if isPushUpToDate && isWorkspaceUpToDate {
				fmt.Printf("✨ Remote workspace on %s is already up to date (no new commits to push).\n", node)
			} else {
				fmt.Printf("✅ Successfully synchronized workspace to %s on %s.\n", remoteWorkDir, node)
			}
		}
	}
	return nil
}

// Pull fetches committed remote changes and integrates them into the local workspace.
func (s *Syncer) Pull(node string, opts PullOptions) error {
	cleanupSSH := s.Runner.EnsureControlMaster(node)
	defer cleanupSSH()

	// Clone in place if the local directory is not yet a Git repository.
	if !s.WS.IsGitRepo {
		return s.pullColdStartClone(node, opts)
	}

	branch := opts.Branch
	if branch == "" {
		branch = s.WS.Branch
	}

	// 0. Protect local tracked changes from a forced hard reset.
	if opts.Force {
		statusRes, statusErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", "status", "--porcelain", "--untracked-files=no")
		if statusErr == nil && strings.TrimSpace(statusRes.Stdout) != "" {
			return fmt.Errorf("cannot force-pull while local workspace has uncommitted tracked changes:\n%s\n💡 Commit or stash local changes before running 'am pull -f'", statusRes.Stdout)
		}
	}

	// 1. Detect the remote operating system.
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	// 2. Push the remote workspace's latest commits into its bare repository.
	if err := s.syncRemoteWorkspaceToBare(node, branch, env, opts.Force); err != nil {
		if newEnv, rErr := s.Runner.RefreshNodeEnv(node); rErr == nil && newEnv.IsWindows != env.IsWindows {
			env = newEnv
			err = s.syncRemoteWorkspaceToBare(node, branch, env, opts.Force)
		}
		if err != nil {
			return err
		}
	}

	var fetchURL string
	fetchArgs := []string{"fetch"}

	if env.IsWindows {
		fetchURL = fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, s.WS.RelPath)
		uploadPackArg := fmt.Sprintf("--upload-pack=\"%s\" -c 'git-upload-pack \"$@\"' --", env.GitShPath)
		fetchArgs = append(fetchArgs, uploadPackArg, fetchURL, branch)
	} else {
		fetchURL = fmt.Sprintf("%s:~/Works/.bare/%s.git", node, s.WS.RelPath)
		fetchArgs = append(fetchArgs, fetchURL, branch)
	}

	if !s.Runner.Quiet {
		fmt.Printf("📥 Fetching latest commits from %s (branch: %s)...\n", node, branch)
	}

	// 3. Fetch FETCH_HEAD locally.
	if _, fetchErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", fetchArgs...); fetchErr != nil {
		return fmt.Errorf("git fetch from %s failed: %w", node, fetchErr)
	}

	// 4. Merge or explicitly reset the local branch to the remote history.
	if opts.Force {
		if !s.Runner.Quiet {
			fmt.Printf("🔄 Force-resetting local branch %q to match remote history on %s...\n", branch, node)
		}
		resetRes, resetErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", "reset", "--hard", "FETCH_HEAD")
		if resetErr != nil {
			return fmt.Errorf("failed to force-reset local workspace to %s:\n%s\n%w", node, resetRes.Stderr, resetErr)
		}
		if !s.Runner.Quiet {
			fmt.Printf("✅ Local workspace forcefully aligned with %s.\n", node)
		}
		return nil
	}

	var mergeArgs []string
	if opts.Rebase {
		mergeArgs = []string{"rebase", "FETCH_HEAD"}
	} else {
		mergeArgs = []string{"merge", "FETCH_HEAD"}
	}

	if !s.Runner.Quiet {
		fmt.Printf("🔄 Merging into local branch %q...\n", branch)
	}

	mergeRes, mergeErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", mergeArgs...)
	if mergeErr != nil {
		return fmt.Errorf("failed to merge incoming commits from %s into local workspace:\n%s\n%w", node, mergeRes.Stderr, mergeErr)
	}

	if !s.Runner.Quiet {
		if strings.Contains(mergeRes.Stdout, "Already up to date.") {
			fmt.Printf("✨ Local workspace is already up to date (no incoming commits from %s).\n", node)
		} else {
			fmt.Printf("✅ Local workspace successfully updated from %s.\n", node)
		}
	}

	return nil
}

// pullColdStartClone clones into the current directory when no local repository exists.
func (s *Syncer) pullColdStartClone(node string, opts PullOptions) error {
	// 1. Reject a non-empty local destination.
	if err := VerifyLocalDirCleanForClone(s.WS.RepoRoot); err != nil {
		return err
	}

	// 2. Detect the remote operating system.
	env, err := s.Runner.DetectNodeEnv(node)
	if err != nil {
		return fmt.Errorf("failed to detect remote node environment for %s: %w", node, err)
	}

	// 3. Use the requested branch or discover the active remote branch.
	branch := opts.Branch
	if branch == "" {
		detectedBranch, _ := s.detectRemoteBranch(node, env)
		if detectedBranch != "" {
			branch = detectedBranch
		}
	}

	// 4. Synchronize the remote workspace's latest commits into its bare repository.
	if err := s.syncRemoteWorkspaceToBare(node, branch, env, false); err != nil {
		return err
	}

	// 5. Build clone arguments.
	var fetchURL string
	var cloneArgs []string
	cloneArgs = append(cloneArgs, "clone")

	if env.IsWindows {
		fetchURL = fmt.Sprintf("%s:C:/Works/.bare/%s.git", node, s.WS.RelPath)
		uploadPackArg := fmt.Sprintf("--upload-pack=\"%s\" -c 'git-upload-pack \"$@\"' --", env.GitShPath)
		cloneArgs = append(cloneArgs, uploadPackArg)
	} else {
		fetchURL = fmt.Sprintf("%s:~/Works/.bare/%s.git", node, s.WS.RelPath)
	}

	if branch != "" {
		cloneArgs = append(cloneArgs, "-b", branch)
	}

	// The final argument must be "." to clone in place without creating a nested project directory.
	cloneArgs = append(cloneArgs, fetchURL, ".")

	if !s.Runner.Quiet {
		if branch != "" {
			fmt.Printf("📦 Initializing local workspace via in-place clone from %s (branch: %s)...\n", node, branch)
		} else {
			fmt.Printf("📦 Initializing local workspace via in-place clone from %s...\n", node)
		}
	}

	// 6. Clone locally.
	if cloneRes, cloneErr := s.Runner.RunLocal(s.WS.RepoRoot, "git", cloneArgs...); cloneErr != nil {
		return fmt.Errorf("failed to clone remote workspace into %s:\n%s\n%w", s.WS.RepoRoot, cloneRes.Stderr, cloneErr)
	}

	// Remove the automatically created origin remote.
	_, _ = s.Runner.RunLocal(s.WS.RepoRoot, "git", "remote", "remove", "origin")

	// 7. Update local workspace state.
	s.WS.IsGitRepo = true
	if curBranch, err := workspace.GetCurrentBranch(s.WS.RepoRoot); err == nil && curBranch != "" {
		s.WS.Branch = curBranch
	}

	if !s.Runner.Quiet {
		fmt.Printf("✅ Local workspace successfully cloned and initialized at %s from %s.\n", s.WS.RepoRoot, node)
	}

	return nil
}

// VerifyLocalDirCleanForClone checks whether the clone destination is empty.
// Remove harmless system files such as .DS_Store, Thumbs.db, .localized, and desktop.ini.
// Reject all other user files or directories to avoid destroying existing contents.
func VerifyLocalDirCleanForClone(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0755)
		}
		return fmt.Errorf("failed to inspect local directory %s: %w", dir, err)
	}

	var benignFiles []string
	var existingItems []string

	for _, entry := range entries {
		name := entry.Name()
		if isBenignSystemFile(name) {
			benignFiles = append(benignFiles, filepath.Join(dir, name))
		} else {
			if entry.IsDir() {
				existingItems = append(existingItems, name+"/")
			} else {
				existingItems = append(existingItems, name)
			}
		}
	}

	if len(existingItems) > 0 {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("local workspace directory %q is not empty and is not managed by Git.\n", dir))
		sb.WriteString("Existing items detected:\n")
		for _, item := range existingItems {
			sb.WriteString(fmt.Sprintf("   - %s\n", item))
		}
		sb.WriteString("\n⚠️  Git clone requires an empty directory to avoid overwriting or corrupting existing files.\n")
		sb.WriteString("👉 Please backup, move, or remove existing files in this directory before pulling.")
		return errors.New(sb.String())
	}

	// Remove harmless system files so an in-place clone can proceed.
	for _, bf := range benignFiles {
		_ = os.Remove(bf)
	}

	return nil
}

func isBenignSystemFile(name string) bool {
	switch strings.ToLower(name) {
	case ".ds_store", "thumbs.db", ".localized", "desktop.ini":
		return true
	default:
		return false
	}
}

// detectRemoteBranch discovers the active branch in the remote workspace or bare repository.
func (s *Syncer) detectRemoteBranch(node string, env *runner.NodeEnv) (string, error) {
	if env.IsWindows {
		return s.detectRemoteBranchWindows(node)
	}
	return s.detectRemoteBranchPOSIX(node)
}

func (s *Syncer) detectRemoteBranchPOSIX(node string) (string, error) {
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)

	// Combine workspace and bare-repository branch discovery in one SSH call.
	detectCmd := fmt.Sprintf(
		"b=\"\"; if [ -d %s ]; then b=$(git -C %s branch --show-current 2>/dev/null); fi; if [ -z \"$b\" ] && [ -d %s ]; then b=$(git --git-dir=%s symbolic-ref --short HEAD 2>/dev/null); fi; printf '%%s' \"$b\"",
		remoteWorkDir, remoteWorkDir, remoteBare, remoteBare,
	)
	res, err := s.Runner.RunSSH(node, detectCmd)
	if err == nil {
		b := strings.TrimSpace(res.Stdout)
		if b != "" {
			return b, nil
		}
	}

	return "", nil
}

func (s *Syncer) detectRemoteBranchWindows(node string) (string, error) {
	psWorkDir := fmt.Sprintf("C:/Works/%s", s.WS.RelPath)
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", s.WS.RelPath)

	// 1. Try the remote workspace.
	checkBranchCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path '%s') { Set-Location '%s'; git branch --show-current }\"", psWorkDir, psWorkDir)
	res, err := s.Runner.RunSSH(node, checkBranchCmd)
	if err == nil {
		b := strings.TrimSpace(res.Stdout)
		if b != "" {
			return b, nil
		}
	}

	// 2. Try the remote bare repository's HEAD.
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (Test-Path '%s') { git --git-dir='%s' symbolic-ref --short HEAD }\"", psBarePath, psBarePath)
	resBare, errBare := s.Runner.RunSSH(node, checkBareCmd)
	if errBare == nil {
		b := strings.TrimSpace(resBare.Stdout)
		if b != "" {
			return b, nil
		}
	}

	return "", nil
}

// syncRemoteWorkspaceToBare pushes remote workspace commits into the bare repository before pulling.
func (s *Syncer) syncRemoteWorkspaceToBare(node, branch string, env *runner.NodeEnv, force bool) error {
	if env.IsWindows {
		return s.syncRemoteWorkspaceToBareWindows(node, branch, force)
	}
	return s.syncRemoteWorkspaceToBarePOSIX(node, branch, force)
}

func (s *Syncer) syncRemoteWorkspaceToBarePOSIX(node, branch string, force bool) error {
	remoteBare := fmt.Sprintf("~/Works/.bare/%s.git", s.WS.RelPath)
	remoteWorkDir := fmt.Sprintf("~/Works/%s", s.WS.RelPath)

	var pushRef string
	if branch != "" {
		pushRef = " " + branch
	}
	forceFlag := ""
	if force {
		forceFlag = "--force "
	}

	if !s.Runner.Quiet {
		fmt.Printf("📤 Syncing commits from remote workspace on %s to bare repository...\n", node)
	}

	// Combine workspace, cleanliness, bare-repository, and push checks in one SSH call.
	combinedCmd := fmt.Sprintf(
		"if [ -d %s ]; then "+
			"if [ -n \"$(cd %s && git status --porcelain 2>/dev/null)\" ]; then echo '__AM_DIRTY__'; fi; "+
			"mkdir -p %s && [ ! -d %s/objects ] && git init --bare %s >/dev/null 2>&1; "+
			"cd %s && git push %s%s%s; "+
			"elif [ -d %s ]; then "+
			"echo '__AM_BARE_ONLY__'; "+
			"else "+
			"echo '__AM_NOT_FOUND__'; exit 12; "+
			"fi",
		remoteWorkDir, remoteWorkDir,
		remoteBare, remoteBare, remoteBare,
		remoteWorkDir, forceFlag, remoteBare, pushRef,
		remoteBare,
	)

	pushRes, pushErr := s.Runner.RunSSH(node, combinedCmd)
	if strings.Contains(pushRes.Stdout, "__AM_DIRTY__") && !s.Runner.Quiet {
		fmt.Printf("ℹ️  Note: Remote workspace on %s has uncommitted changes (only committed changes will be pulled).\n", node)
	}

	if pushErr != nil {
		if strings.Contains(pushRes.Stdout, "__AM_NOT_FOUND__") {
			return fmt.Errorf("remote repository not found on %s (neither workspace at %s nor bare repo at %s exists)", node, remoteWorkDir, remoteBare)
		}
		errStr := strings.TrimSpace(pushRes.Stderr + " " + pushRes.Stdout)
		if strings.Contains(errStr, "src refspec") || strings.Contains(errStr, "unknown revision") {
			if !s.Runner.Quiet {
				fmt.Printf("⚠️  Branch %q not found in remote workspace on %s; checking bare repository...\n", branch, node)
			}
			return nil
		}
		return fmt.Errorf("failed to sync remote workspace commits to bare repository on %s:\n%s\n%w", node, pushRes.Stderr, pushErr)
	}

	return nil
}

func (s *Syncer) syncRemoteWorkspaceToBareWindows(node, branch string, force bool) error {
	relPath := s.WS.RelPath
	psBarePath := fmt.Sprintf("C:/Works/.bare/%s.git", relPath)
	psWorkDir := fmt.Sprintf("C:/Works/%s", relPath)

	// 1. Check whether the remote workspace exists.
	checkWorkDirCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path '%s'\"", psWorkDir)
	resWorkDir, _ := s.Runner.RunSSH(node, checkWorkDirCmd)
	if strings.EqualFold(strings.TrimSpace(resWorkDir.Stdout), "True") {
		// Check the existing remote workspace for uncommitted changes.
		dirtyCheckCmd := fmt.Sprintf("powershell -NoProfile -Command \"cd '%s'; git status --porcelain\"", psWorkDir)
		if statusRes, statusErr := s.Runner.RunSSH(node, dirtyCheckCmd); statusErr == nil && len(strings.TrimSpace(statusRes.Stdout)) > 0 {
			if !s.Runner.Quiet {
				fmt.Printf("ℹ️  Note: Remote workspace on %s has uncommitted changes (only committed changes will be pulled).\n", node)
			}
		}

		if !s.Runner.Quiet {
			fmt.Printf("📤 Syncing commits from remote workspace on %s to bare repository...\n", node)
		}

		// Create the bare repository if needed, then push the workspace's current branch into it.
		var pushRef string
		if branch != "" {
			pushRef = " " + branch
		}
		forceFlag := ""
		if force {
			forceFlag = "--force "
		}
		pushCmd := fmt.Sprintf("powershell -NoProfile -Command \"if (-not (Test-Path '%s')) { New-Item -ItemType Directory -Force -Path '%s' | Out-Null; git init --bare '%s' | Out-Null }; Set-Location '%s'; git push %s'%s'%s\"",
			psBarePath, psBarePath, psBarePath, psWorkDir, forceFlag, psBarePath, pushRef)
		if pushRes, pushErr := s.Runner.RunSSH(node, pushCmd); pushErr != nil {
			errStr := strings.TrimSpace(pushRes.Stderr + " " + pushRes.Stdout)
			if strings.Contains(errStr, "src refspec") || strings.Contains(errStr, "unknown revision") {
				if !s.Runner.Quiet {
					fmt.Printf("⚠️  Branch %q not found in remote workspace on %s; checking bare repository...\n", branch, node)
				}
				return nil
			}
			return fmt.Errorf("failed to sync remote workspace commits to bare repository on Windows node %s:\n%s\n%w", node, pushRes.Stderr, pushErr)
		}
		return nil
	}

	// If the workspace is absent, check for a bare repository.
	checkBareCmd := fmt.Sprintf("powershell -NoProfile -Command \"Test-Path '%s'\"", psBarePath)
	resBare, _ := s.Runner.RunSSH(node, checkBareCmd)
	if !strings.EqualFold(strings.TrimSpace(resBare.Stdout), "True") {
		return fmt.Errorf("remote repository not found on Windows node %s (neither workspace at %s nor bare repo at %s exists)", node, psWorkDir, psBarePath)
	}

	return nil
}
