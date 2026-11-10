/* am 审查报告数据与视图逻辑 */
const REPORT_DATA = {
  meta: {
    commit: "aa06fae (2026-11-10)",
    date: "2026-11-10",
    loc: "~2,100"
  },
  verdict: {
    text: "架构与核心决策落地良好，构建与测试全部通过，代码分层清晰、注释充分。但存在 1 个高危数据破坏级缺陷（untracked pull 的 rsync 路径会同步整个远端目录含 .git）、1 个高危功能缺陷（revoke 后 SSH 配置块清理失效）、以及若干中低危问题（--json 空实现、标签前缀碰撞、探测无超时、大文件门禁未覆盖 pull 方向等）。建议优先修复 F1/F3/F5 后再投入真实多机使用。"
  },
  tabs: [
    { id: "requirements", label: "需求符合度" },
    { id: "findings", label: "缺陷清单" },
    { id: "suggestions", label: "改进建议" },
    { id: "about", label: "审查说明" }
  ],

  reqs: {
    file: [
      { name: "统一 Works 基准目录（~/Works，Windows 固定 C:\\Works）", status: "✅ 符合", note: "workspace.DetectContext 双平台实现一致" },
      { name: "取消 path 参数，Git 根目录自动检测", status: "✅ 符合", note: "git rev-parse --show-toplevel，任意子目录可用" },
      { name: "仓库必须位于 Works 之下，否则拒绝", status: "⚠️ 部分符合", note: "实现正确，但 '..' 前缀判断会误伤 '..' 开头的合法目录名", refs: "F15" },
      { name: "Bare 库集中存放 ~/Works/.bare/<rel>.git", status: "✅ 符合", note: "POSIX 与 Windows 路径均已实现" },
      { name: "首次推送全自动冷启动（建 bare → push → clone）", status: "✅ 符合", note: "两平台均实现自动 init 与 clone" },
      { name: "Dirty Tree 保护（远端有未提交修改则停止合并告警）", status: "✅ 符合", note: "push 方向完整实现；pull 方向依赖 git merge 自身失败兜底", refs: "F10" },
      { name: "仅同步当前活跃分支，-b 可覆盖", status: "✅ 符合", note: "默认取 git branch --show-current" },
      { name: "untracked 独立子命令 + rsync/tar 双协议", status: "⚠️ 部分符合", note: "push 方向双协议可用；pull 的 rsync 实现有严重缺陷（同步整个目录含 .git），tar 方向正常", refs: "F1" },
      { name: "大文件门禁（默认 25M，可配置）", status: "⚠️ 部分符合", note: "仅 push 方向生效；pull 方向完全未做大小检查", refs: "F9" },
      { name: "--delete 删除目标端多余文件", status: "⚠️ 部分符合", note: "仅 push 生效且与 --files-from 组合存在误删风险；pull 不支持", refs: "F2 / F16" },
      { name: "--dry-run 预览", status: "✅ 符合", note: "push/pull 均支持（pull 的 dry-run 不含大小门禁信息）" },
      { name: "--no-checkout / --force / --rebase 选项", status: "✅ 符合", note: "均已实现" }
    ],
    auth: [
      { name: "受控节点池 nodes.json + node add/rm/list", status: "✅ 符合", note: "XDG 配置目录，幂等添加" },
      { name: "严禁扫描全局 ~/.ssh/config", status: "✅ 符合", note: "仅操作纳管池节点" },
      { name: "本地权限账本 auth_ledger.json", status: "✅ 符合", note: "grant/revoke 同步更新" },
      { name: "grant：公钥嗅探或静默生成 ed25519", status: "✅ 符合", note: "Windows/POSIX 双路径，含 ssh-keygen 兜底" },
      { name: "grant：authorized_keys 打标注入 + chmod 校准", status: "⚠️ 部分符合", note: "逻辑正确；Windows PowerShell utf8 编码在 PS5.1 下会产生 BOM，与规范“无 BOM”冲突，需实测", refs: "F6" },
      { name: "grant：直连闭环探活 + --no-verify", status: "⚠️ 部分符合", note: "已实现；但探活失败仅警告仍 exit 0，ssh -G 对不存在主机不报错，存在幽灵授权风险", refs: "F14" },
      { name: "revoke：按标签精准剔除公钥", status: "⚠️ 部分符合", note: "标签匹配无边界，from=node-a 会误删 node-ab 的授权；且客户端 SSH 配置块清理逻辑失效", refs: "F5 / F3" },
      { name: "listauth 本地账本 / --check 远程对照双模式", status: "✅ 符合", note: "并发轮询 + diff 表格输出" },
      { name: "--json JSON 输出", status: "❌ 未实现", note: "参数被解析但从未使用，输出仍是表格", refs: "F4" },
      { name: "--timeout 探测超时（设计默认 3s）", status: "❌ 未实现", note: "RunSSH 无任何超时参数，死节点会长时间挂起", refs: "F7" },
      { name: "幂等防重：重复公钥更新时间戳而非堆叠", status: "⚠️ 部分符合", note: "实现为“已存在则整体跳过”，不更新 granted_at", refs: "F20" },
      { name: "改动前 .bak 快照 + 原子写入", status: "⚠️ 部分符合", note: "POSIX 删除路径有 tmp+mv 原子写；无任何 .bak 备份", refs: "F20" },
      { name: "Windows 管理员 authorized_keys 适配", status: "✅ 符合", note: "ProgramData\\ssh 路径已覆盖（BOM 风险见 F6）" },
      { name: "授权 tag 格式规范（含 by=control-host）", status: "⚠️ 部分符合", note: "实现缺少 by= 字段，key comment 未改写为 am-auth@<node>", refs: "F20" },
      { name: "源端 SSH client 配置自动下发（grant 时确保 from 可解析 to）", status: "⚠️ 部分符合", note: "功能已实现且超出原 spec；但 revoke 清理逻辑有 bug 导致配置残留", refs: "F3" },
      { name: "账本/节点 JSON 数据格式", status: "✅ 符合", note: "与设计文档字段一致" }
    ]
  },

  todos: [
    {
      title: "目录与数据管理",
      status: "⚠️ 部分符合",
      desc: "将各电脑 Agent 数据收集到本机 / 分发到各电脑 Agent 目录",
      detail: "push/pull/untracked 已覆盖 Git 提交历史与未追踪文件的双向同步，骨架可用；但 pull 的 rsync 路径（F1）与 --delete 语义（F2）存在数据安全风险，且未涉及 TODO 语义中的“Agent 数据”专用通道（如会话记录、日志采集）。"
    },
    {
      title: "权限分配与动态调整",
      status: "⚠️ 部分符合",
      desc: "为 Agents 分配访问权限 / 按任务实时调整权限并进行数据采集",
      detail: "grant/revoke/listauth/node 四件套已实现静态授权生命周期；“按任务实时调整”依赖人工重复执行 grant/revoke（与设计哲学一致），但缺少与任务/数据采集的联动，以及 --json/--timeout 等已声明能力。"
    }
  ],

  findings: [
    {
      id: "F1", severity: "critical", category: "正确性 / 数据安全",
      title: "untracked pull 的 rsync 路径同步整个远端目录（含 .git 与已跟踪文件）",
      locations: ["internal/untracked/untracked.go:281-294"],
      desc: "syncPull 的 POSIX rsync 分支先在远端生成 /tmp/am-pull-list.txt 文件清单，但随后执行的 rsync 命令完全没有引用该清单（无 --files-from / --include-from），而是直接同步远端工作区根目录到本地仓库根目录：rsync -avz <node>:~/Works/<rel>/ ./。这会把远端的 .git 目录、所有已跟踪文件一并拉入本地，既违背“仅同步未追踪文件”的命令语义，又可能覆盖/合并本地 .git 造成仓库损坏。/tmp/am-pull-list.txt 是死代码。",
      evidence: "remoteListCmd := fmt.Sprintf(\"cd %s && git status --porcelain -uall | grep '^?? ' | cut -c4- > /tmp/am-pull-list.txt\", remoteWorkDir)\nm.Runner.RunSSH(opts.Node, remoteListCmd)\n// ... 清单生成后从未被使用 ...\nrsyncArgs := []string{\n    \"-avz\",\n    fmt.Sprintf(\"%s:%s/\", opts.Node, remoteWorkDir),\n    \"./\",\n}",
      suggestion: "改为与 tar 分支一致的做法：要么用 --files-from 传递远端清单（需先拉取清单到本地或改用 --files-from=- 从 stdin 读），要么在远端用 tar 流输出清单文件再过滤；至少应排除 .git 并仅传输 ?? 文件。当前实现建议在修复前禁用 rsync pull 或标注为 broken。"
    },
    {
      id: "F2", severity: "high", category: "数据安全",
      title: "untracked push --delete 与 --files-from 组合可能删除远端工作区中未列出的文件",
      locations: ["internal/untracked/untracked.go:159-163", "internal/untracked/untracked.go:174-178"],
      desc: "rsync 命令同时使用 --files-from=<仅未跟踪文件清单> 与 --delete。--delete 会删除传输根目录下“发送端清单中不存在”的文件——由于清单只包含未跟踪文件，远端工作区中所有已跟踪文件（源码、README 等）都不在清单内，存在被 rsync 判定为 extraneous 而删除的风险，属于高危误删场景。",
      evidence: "rsyncArgs := []string{\"-avz\", \"--files-from=\" + tmpList.Name(), \"./\", rsyncDest}\nif opts.Delete {\n    rsyncArgs = append(rsyncArgs, \"--delete\")\n}",
      suggestion: "--delete 语义需要重新定义：若意图是“删除远端同名未跟踪文件”，应改用 --delete-missing-args 或限定在独立同步目录；若保留当前组合，必须在文档/帮助中显著警告并增加交互确认。同时建议为 tar 协议补齐等价的 --delete 或明确不支持。"
    },
    {
      id: "F3", severity: "high", category: "正确性",
      title: "removeSSHClientConfig 删除逻辑失效：只删除注释行，Host 配置块完整残留（POSIX 与 Windows 同病）",
      locations: ["internal/auth/auth.go:588-640"],
      desc: "注入的配置块结构为「# am-managed: target=X 注释行 → Host X → HostName/User/Port 缩进行」。删除逻辑在遇到标签行后置 skip=1，但当下一行是该块自己的 `Host X` 行时，awk/PowerShell 规则把它当作“下一个块的起始”从而 skip=0 并继续 print——结果仅注释行被删除，Host 及其全部属性行原样保留。revoke 后源节点 ~/.ssh/config 中仍残留指向 toNode 的 Host 规则（虽密钥已删、实际无法登录，但配置脏数据残留，且再次 grant 时会误判“已配置”而跳过重建）。",
      evidence: "awk 规则：\n  /# am-managed: target=node-x/ { skip=1; next }\n  skip && /^[[:space:]]*Host[[:space:]]+/ { skip=0 }   // Host 行被当作终止符并 print\n  skip && /^[[:space:]]*$/ { skip=0; next }\n  skip { next }\n  { print }",
      suggestion: "修正块边界判定：标签行之后的第一行 Host 属于本块应跳过；应改为“跳过标签行 + 其后直到下一个非缩进 Host/新块起始或文件尾”的状态机，或改为按整段正则匹配「注释行 + Host 行 + 缩进行」一次性删除。Windows PowerShell 版本存在完全相同的逻辑错误，需同步修复。"
    },
    {
      id: "F4", severity: "high", category: "功能缺失",
      title: "am listauth --json 是空实现：参数被解析但从未使用",
      locations: ["cmd/am/main.go:373-401", "internal/auth/auth.go:199"],
      desc: "handleListAuth 解析 --json 并将 jsonOutput 传入 AuthManager.ListAuth，但 ListAuth 函数体内从未引用该参数，所有分支（本地账本、单机查询、--check 对照）均输出表格文本。帮助文档承诺的 JSON 输出不存在。",
      evidence: "func (a *AuthManager) ListAuth(targetNode string, checkRemote, jsonOutput bool) error {\n    // ... 函数体内 jsonOutput 未被使用 ...\n}",
      suggestion: "实现 JSON 输出：本地账本模式 marshal AuthLedger；--check 模式 marshal DiffResult 列表；单机模式 marshal RemoteKeyEntry 列表。建议抽出独立 print 函数并共用数据组装逻辑。"
    },
    {
      id: "F5", severity: "high", category: "正确性 / 安全",
      title: "授权标签匹配无边界：revoke/清理时 from=node-a 会误删 node-ab 等前缀相同节点的授权",
      locations: ["internal/auth/auth.go:719", "internal/auth/auth.go:594", "internal/auth/auth.go:764", "internal/auth/auth.go:630", "internal/auth/auth.go:605"],
      desc: "removeAuthorizedKey 与 removeSSHClientConfig 均以 `# am-managed: from=<node>` / `target=<node>` 作为子串/正则模式匹配，未加结束边界。节点名 node-a 是 node-ab、node-a2 的前缀，revoke node-a 会连带删除 node-ab 的 authorized_keys 条目与 SSH 配置块。POSIX awk/-like/grep 与 Windows -like/正则全部受影响；且节点名中的正则元字符（如 . * [ ）未转义，可能匹配错误内容。",
      evidence: "tagPrefix := fmt.Sprintf(\"# am-managed: from=%s\", fromNode)  // 无边界\nawk \"/%s/ { skip=1; next }\"  // node-a 匹配 node-ab",
      suggestion: "匹配时补充边界：标签参数后应跟空白或行尾（如 `from=node-a( |$)`），Windows -like 模式改为 `*from=node-a *` 并注意 granted_at 总在其后；同时对节点名做白名单校验（限制为 [A-Za-z0-9._-]）从根本上消除注入与碰撞。"
    },
    {
      id: "F6", severity: "high", category: "跨平台 / 需实测",
      title: "Windows PowerShell -Encoding utf8 在 PS5.1 下产生 BOM，可能破坏 authorized_keys / ssh config 首行解析",
      locations: ["internal/auth/auth.go:568", "internal/auth/auth.go:619", "internal/auth/auth.go:685", "internal/auth/auth.go:750"],
      desc: "设计规范明确要求 PowerShell 写入 UTF-8 无 BOM。但 Add-Content/Set-Content -Encoding utf8 在 Windows PowerShell 5.1（powershell.exe 默认版本）中写出的是带 BOM 的 UTF-8。若 authorized_keys 或 ~/.ssh/config 是新建文件，BOM 会附着在首行（可能是注释或 Host 行）上：sshd 可能无法解析带 BOM 的公钥行；ssh_config 遇到无法识别的首行选项可能报 Bad configuration option，最坏情况导致该节点 SSH 配置整体失效。",
      evidence: "Add-Content -Path $file -Value @($tag, $fullKey) -Encoding utf8\n$out | Set-Content -Path $cfgFile -Encoding utf8",
      suggestion: "改用 [System.IO.File]::AppendAllText/WriteAllText + New-Object System.Text.UTF8Encoding($false) 显式无 BOM 编码；或检测 PS 版本使用 utf8NoBOM（PS7+）。此项需在真实 Windows 节点实测确认影响面。"
    },
    {
      id: "F7", severity: "medium", category: "健壮性 / 规范符合度",
      title: "SSH 探测无超时机制；设计中的 --timeout <sec>（默认 3s）未实现",
      locations: ["internal/runner/runner.go:76-103", "internal/auth/auth.go:225-263", "cmd/am/main.go:93-111"],
      desc: "RunSSH 调用 ssh 时未传 -o ConnectTimeout，listauth --check 对 nodes.json 中每个节点并发探测，若某节点宕机或网络不通，TCP 连接超时可能长达数十秒至数分钟，整个命令被拖死。设计文档明确声明 --timeout 参数与默认 3s，均未落地。",
      evidence: "cmd := exec.Command(\"ssh\", node, remoteCmd)  // 无 ConnectTimeout",
      suggestion: "为 RunSSH 增加可配置选项（如 -o ConnectTimeout=N -o BatchMode=yes），listauth --check 时传入较短超时；实现 --timeout 参数解析。"
    },
    {
      id: "F8", severity: "medium", category: "规范符合度",
      title: "listauth --check 漂移对照不校验公钥指纹，仅比对 from 节点名",
      locations: ["internal/auth/auth.go:290-296"],
      desc: "设计样例输出为 “Matched tag & key fingerprint”，实现中 in_sync 判定只检查 act.FromNode == g.From，未比对 Fingerprint。同一 from 节点轮换了密钥（远端存在新旧两条 tagged key，或远端是另一把同名节点的钥匙）时仍会显示 in_sync，掩盖真实漂移。",
      evidence: "for _, act := range actualEntries {\n    if act.FromNode == g.From {\n        found = true\n        break\n    }\n}",
      suggestion: "in_sync 判定增加指纹比对：act.Fingerprint == g.Fingerprint 才算完全同步；指纹不一致时输出新的状态（如 key_mismatch）并在 detail 中展示两边指纹。"
    },
    {
      id: "F9", severity: "medium", category: "规范符合度",
      title: "大文件门禁仅覆盖 push 方向，pull 方向完全未做大小检查",
      locations: ["internal/untracked/untracked.go:198-308"],
      desc: "设计规范要求 “All candidate files must pass the large-file pre-flight gate before transfer”。syncPull 在 Windows 与 POSIX 两个分支中均未调用 parseByteSize/maxBytes 做任何过滤，远端超大文件会被直接拉回本地（tar/rsync 均无限制）。",
      evidence: "func (m *UntrackedManager) syncPull(opts SyncOptions, proto string, maxBytes int64, env *runner.NodeEnv) error {\n    // maxBytes 参数未被使用，无任何大小检查",
      suggestion: "pull 前在远端执行 du/stat 预扫描（或在 tar/rsync 输出中统计），对超过 --max-size 的文件告警或拦截；至少在 dry-run 输出中标注超限文件。"
    },
    {
      id: "F10", severity: "medium", category: "规范符合度",
      title: "远端工作区更新使用 git pull 而非 --ff-only，分叉时会静默产生 merge commit",
      locations: ["internal/syncer/syncer.go:137", "internal/syncer/syncer.go:225"],
      desc: "设计要求远端 clean 时 “自动 Fast-Forward 快速合并”。实现为 git checkout <branch> && git pull <bare> <branch>，git pull 默认允许 merge commit——若远端工作区与 bare 历史分叉（例如远端有本地提交），会自动生成合并提交而非按预期停止。这与 dirty 检查保护的“保守”哲学不一致。",
      evidence: "pullRemoteCmd := fmt.Sprintf(\"cd %s && git checkout %s && git pull %s %s\", remoteWorkDir, branch, remoteBare, branch)",
      suggestion: "改为 git pull --ff-only，非快进时输出明确错误并保留 bare 数据（与 dirty 保护一致的告警路径）。"
    },
    {
      id: "F11", severity: "medium", category: "正确性",
      title: "文件名含特殊字符（git C-style 引用/非 ASCII）时 push 静默跳过文件",
      locations: ["internal/untracked/untracked.go:92-96", "internal/untracked/untracked.go:321-325"],
      desc: "git status --porcelain 对含空格/非 ASCII/控制字符的文件名输出 C-style 转义形式（如 \"dir/\\303\\244.txt\"）。代码仅 strings.Trim 去掉首尾引号，内层八进制转义原样保留，导致 os.Stat(fullPath) 失败后被 continue 静默丢弃——文件既不传输也不告警。同理 tar -T / cut -c4- 链路中的带引号文件名也会传输出错的名字。",
      evidence: "rel := strings.TrimPrefix(line, \"?? \")\nrel = strings.Trim(rel, \"\\\"\")\nfiles = append(files, rel)\n// ...\nfi, err := os.Stat(fullPath)\nif err != nil {\n    continue   // 静默跳过",
      suggestion: "使用 git status --porcelain -z（NUL 分隔）+ -c core.quotepath=false 获取原始文件名；对 os.Stat 失败的文件输出 warning 而非静默 continue。"
    },
    {
      id: "F12", severity: "medium", category: "正确性",
      title: "DetectNodeEnv 将非 Linux/Darwin 的类 Unix 系统（FreeBSD、SunOS 等）误判为 Windows",
      locations: ["internal/runner/runner.go:162-189"],
      desc: "探测逻辑为：uname -s 输出含 darwin/linux → POSIX；否则尝试 PowerShell 探测 Git sh.exe；PowerShell 探测也失败时无条件降级为 Windows。FreeBSD/OpenBSD 等 Unix 的 uname -s 输出不匹配前两者，PowerShell 必然失败，于是被当作 Windows 处理，后续所有 POSIX 命令（mkdir/cat/awk/tar）在其上执行将全部报错。",
      evidence: "if strings.Contains(out, \"darwin\") || strings.Contains(out, \"linux\") {\n    return &NodeEnv{IsWindows: false}, nil\n}\n// ... PowerShell 探测失败后：\nreturn &NodeEnv{IsWindows: true, GitShPath: `C:\\Program Files\\Git\\bin\\sh.exe`}, nil",
      suggestion: "将白名单改为黑名单思路：uname 成功但输出非 Windows 特征时按 POSIX 处理；仅当 PowerShell 探测明确成功或 ssh 报错信息指向 cmd/powershell 时才判定 Windows；无法判定时返回明确错误而非猜测。"
    },
    {
      id: "F13", severity: "medium", category: "正确性 / CLI",
      title: "子命令位置的 -v 会触发版本输出而非执行命令",
      locations: ["cmd/am/main.go:181-208"],
      desc: "main 在分发子命令前对全部 os.Args 做全局扫描，任何位置出现的 -v/--version 都会直接打印版本并退出。同样地，am push node -v、am listauth -v 等直觉用法都会得到版本号而非执行命令。--verbose/-q 的全局消费是合理的，但 -v 与子命令选项语义冲突。",
      evidence: "for i := 1; i < len(os.Args); i++ {\n    case \"-v\", \"--version\":\n        showVersion = true\n}\nif showVersion {\n    fmt.Printf(\"am version %s\\n\", version)\n    os.Exit(0)\n}",
      suggestion: "仅当 -v/--version 出现在首个子命令参数之前时才视为版本请求；或在子命令解析阶段将未知 flag 报错而非静默忽略。"
    },
    {
      id: "F14", severity: "medium", category: "正确性 / 语义",
      title: "grant 探活失败仅警告仍 exit 0；ssh -G 对不存在主机不报错，存在“幽灵授权”",
      locations: ["internal/auth/auth.go:138-161", "internal/auth/auth.go:466-472"],
      desc: "两个叠加问题：(1) verifyDirectConnection 失败时 Grant 打印提示后 return nil，进程退出码为 0，脚本/CI 无法感知授权未闭环。(2) ResolveLocalSSHConfig 使用 ssh -G 解析 toNode，ssh -G 对不存在的 Host 别名依然 exit 0（hostname 原样回显），因此 from→to 的 SSH 配置会基于错误属性生成；若 toNode 在 fromNode 上本就不存在别名，后续探活失败但整体仍报成功。",
      evidence: "if err := a.verifyDirectConnection(fromNode, toNode); err != nil {\n    fmt.Printf(\"⚠️  Notice: ... probe ... failed\")\n    ...\n    return nil   // 仍然返回成功",
      suggestion: "探活失败时建议返回错误或至少以非零退出码/明确 FAILED 状态收尾；ssh -G 结果应校验 hostname 是否等于别名本身（即无匹配 Host 块时 ssh -G 会回显原名，可借此检测别名是否真实存在于本地配置）。"
    },
    {
      id: "F15", severity: "low", category: "正确性",
      title: "workspace Works 边界校验的 '..' 前缀判断误伤合法目录名",
      locations: ["internal/workspace/workspace.go:41-43"],
      desc: "strings.HasPrefix(relPath, \"..\") 会把 Works 下以 '..' 开头的合法目录（如 ~/Works/..cache/repo，relPath='..cache/repo'）误判为越界拒绝。正确判断应为 relPath == \"..\" 或以 \"../\"（含 Windows 分隔符）开头。",
      evidence: "if err != nil || strings.HasPrefix(relPath, \"..\") || relPath == \".\" {",
      suggestion: "改为 relPath == \"..\" || strings.HasPrefix(relPath, \"..\"+string(os.PathSeparator))，或先 filepath.IsLocal(relPath)（Go 1.20+）再排除 \".\"。"
    },
    {
      id: "F16", severity: "low", category: "规范符合度",
      title: "pull 不支持 --delete；Windows pull 忽略 --proto 恒使用 tar",
      locations: ["internal/untracked/untracked.go:198-308"],
      desc: "帮助文档声明 --delete “删除目标端不存在于源端的文件”，但 syncPull 两个分支均未实现删除语义（Delete 字段只在 push rsync 分支使用）。Windows pull 分支无论 --proto rsync|tar 都走 tar 管道，用户显式指定 rsync 时被静默降级。",
      evidence: "if env.IsWindows {\n    // ... 无论 proto 值，直接构造 tarPullCmd ...\n}",
      suggestion: "pull 方向明确 --delete 的语义（删除本地多余未跟踪文件需格外谨慎，建议默认禁用并文档说明）；Windows pull 若不支持 rsync 应对 --proto rsync 显式报错而非静默降级。"
    },
    {
      id: "F17", severity: "low", category: "CLI 健壮性",
      title: "未知 flag 与多余位置参数被静默忽略；node add 幂等仍打印“Registered”",
      locations: ["cmd/am/main.go:404-430", "cmd/am/main.go:261-312"],
      desc: "各 handler 的参数解析循环中，不以 '-' 开头之外的分支会把未知 --flag 直接丢弃（如 am push node --bogus 照常执行）；am node add a b 多余参数忽略；AddNode 幂等命中时仍输出 “✅ Registered”（实际未变更）。",
      evidence: "} else if !strings.HasPrefix(arg, \"-\") {\n    positional = append(positional, arg)\n}\n// 其余未知 flag 无任何 else 分支",
      suggestion: "对未识别的 - 开头参数打印 warning 或报错；AddNode 返回是否实际新增，CLI 据此输出 “already exists”。"
    },
    {
      id: "F18", severity: "low", category: "安全 / 健壮性",
      title: "节点名、分支名、仓库相对路径未校验即拼接进远程 shell 命令",
      locations: ["internal/syncer/syncer.go:151-168", "internal/auth/auth.go:495-507", "internal/auth/auth.go:576-585", "internal/untracked/untracked.go:170-184"],
      desc: "remoteWorkDir/remoteBare/targetHost/fromNode 等均通过 fmt.Sprintf 直接嵌入 sh -c / powershell -Command 字符串。节点名来自 ~/.ssh/config（用户可控），仓库相对路径来自本地目录名——含空格、引号、$()、; 等字符时会破坏命令或产生注入。属本地用户对自身基础设施的信任边界内风险，但健壮性上应收敛。",
      evidence: "shScript := fmt.Sprintf(`sh -c ' ... grep ... \"%s\" ...'`, targetHost)",
      suggestion: "对 node 名、branch、relPath 做白名单字符校验（拒绝空白与 shell 元字符）；路径统一用单引号包裹并对单引号转义；中长期可考虑将远程命令改为 base64 编码传输（与 PowerShell EncodedCommand 同思路）。"
    },
    {
      id: "F19", severity: "low", category: "正确性",
      title: "POSIX ssh config 追加使用 printf \"%s\" 格式化，配置块内容含 % 时行为异常",
      locations: ["internal/auth/auth.go:576-585"],
      desc: "ensureSSHClientConfig 的 POSIX 分支把整个配置块作为 printf 的格式串拼入脚本：printf \"\\n%s\\n\" 中的 %s 被 fmt.Sprintf 替换为含真实换行的 block——block 若含 % 字符（如 HostName/User 中出现）会被 printf 再次解释，产生错误输出。",
      evidence: "printf \"\\n%s\\n\" >> ~/.ssh/config   // block 被内联进 format string",
      suggestion: "改为 printf '%s\\n' \"$block\" 形式（block 作为参数而非格式串），或改用 heredoc / base64 解码写入。"
    },
    {
      id: "F20", severity: "low", category: "规范符合度 / 文档漂移",
      title: "多处设计规范未落地或与实现不一致",
      locations: ["internal/auth/auth.go", "cmd/am/main.go:18-39", "auth_design.html", "file_sync_design.html"],
      desc: "汇总：(1) --timeout 未实现（F7）；(2) --json 空实现（F4）；(3) tag 缺 by=control-host 字段，公钥 comment 未规范为 am-auth@<node>；(4) 幂等场景未按规范“更新时间戳”而是整体跳过；(5) .bak 快照备份完全缺失；(6) root help 缺少设计稿中的 “Context & Directory Resolution” 段落。",
      evidence: "tagComment := fmt.Sprintf(\"# am-managed: from=%s granted_at=%s\", fromNode, now)  // 无 by= 字段",
      suggestion: "按设计定稿逐项补齐或修订设计文档，使两者保持一致；建议将规范符合性检查纳入 CI（如 help 文本快照测试）。"
    },
    {
      id: "F21", severity: "low", category: "健壮性",
      title: "nodes.json / auth_ledger.json 写入非原子，崩溃可能产生半截 JSON",
      locations: ["internal/config/config.go:158-168", "internal/config/config.go:268-277"],
      desc: "saveNodesUnlocked/saveLedgerUnlocked 直接 os.WriteFile 覆盖目标文件，进程在写入中途被 kill 会留下截断 JSON（读路径有 corrupted 检测兜底，但用户需手工修复）。",
      evidence: "return os.WriteFile(m.nodesFilePath(), data, 0644)",
      suggestion: "采用 tmp 文件 + os.Rename 原子替换（与 untracked 清理 authorized_keys 的 tmp+mv 思路一致）。"
    },
    {
      id: "F22", severity: "low", category: "跨平台 / 需实测",
      title: "Windows push/pull 的 git 远程命令依赖 sh.exe 包装与远端默认 shell 假设，较脆弱",
      locations: ["internal/syncer/syncer.go:78", "internal/syncer/syncer.go:255", "internal/runner/runner.go:174-188"],
      desc: "receive-pack/upload-pack 通过 “<GitShPath> -c 'git-receive-pack \"$@\"' --” 包装执行，其中单引号能否被正确剥离取决于远端 sshd DefaultShell（powershell vs cmd 解析不同）；GitShPath 探测失败时硬编码 C:\\Program Files\\Git\\bin\\sh.exe，非默认安装路径会失效。",
      evidence: "receivePackArg := fmt.Sprintf(\"--receive-pack=\\\"%s\\\" -c 'git-receive-pack \\\"$@\\\"' --\", env.GitShPath)",
      suggestion: "建议实测覆盖 cmd/powershell 两种 DefaultShell；可考虑改用 git -c uploadpack.allow* 或在远端写 wrapper 脚本的方式降低引号层数。"
    },
    {
      id: "F23", severity: "low", category: "可维护性 / 测试",
      title: "测试覆盖不均：syncer、untracked 扫描、auth 流程无测试；workspace 测试硬编码本机路径",
      locations: ["internal/syncer/", "internal/untracked/untracked_test.go", "internal/workspace/workspace_test.go"],
      desc: "syncer 包无任何测试；getLocalUntrackedFiles、parseManagedAuthorizedKeys 边界、removeSSHClientConfig 的 awk/PS 脚本均无测试（F3 这类 bug 正是缺测试漏网的典型）；workspace_test 硬编码期望 RelPath=2-scripts/ops/agents_management，仅在本机仓库布局下有效。",
      evidence: "internal/syncer/ — [no test files]",
      suggestion: "为远程脚本生成逻辑补 golden-file/字符串断言测试（不依赖真实 SSH）；workspace 测试改为临时目录构造 ~/Works 结构或注入 worksRoot 参数。"
    },
    {
      id: "F24", severity: "low", category: "语义",
      title: "账本在探活验证之前记录；探活失败时账本仍包含该 grant",
      locations: ["internal/auth/auth.go:133-135", "internal/auth/auth.go:138-161"],
      desc: "RecordGrant 在 verifyDirectConnection 之前执行，探活失败仅告警时账本已记录该授权。由于公钥确实已注入 authorized_keys，账本与远端实际状态一致，语义上可辩护；但与 F14 的“幽灵授权”组合后，用户容易误以为链路已验证。",
      evidence: "if err := a.Cfg.RecordGrant(fromNode, toNode, keyType, fingerprint); err != nil { ... }\n// [4/4] 探活在此之后",
      suggestion: "如采纳 F14 的非零退出建议，可在探活失败时于账本记录中追加 verified=false 字段，提升可审计性。"
    }
  ],

  suggestions: [
    {
      priority: "critical",
      title: "立即修复 untracked pull rsync 全量同步缺陷（F1）",
      desc: "当前 am untracked pull <node>（默认 rsync）会把远端整个工作区含 .git 拉入本地仓库根目录，存在覆盖本地 .git 的严重风险。修复前建议在 syncPull 的 rsync 分支直接返回“不支持”错误，强制走 --proto tar。"
    },
    {
      priority: "high",
      title: "修复 SSH 配置块清理与标签边界匹配（F3 / F5）",
      desc: "revoke 流程目前会残留 Host 配置块，且节点名前缀碰撞可误删其他节点的授权。建议为远程文件编辑逻辑补充 golden 测试，并对节点名做字符白名单校验。"
    },
    {
      priority: "high",
      title: "落地 --json 与 --timeout，补齐大文件门禁 pull 方向（F4 / F7 / F9）",
      desc: "这三项均为设计文档已承诺但未实现/未覆盖的能力，补齐后 listauth 可脚本化、--check 不再被死节点拖死、pull 方向满足规范的传输前门禁。"
    },
    {
      priority: "medium",
      title: "收敛 Windows 端编码与 shell 依赖风险（F6 / F22）",
      desc: "统一改用无 BOM 的 UTF8 写入；为 receive-pack/upload-pack 的 sh.exe 包装增加对远端 DefaultShell 的探测或回退路径，并在真实 Windows 节点完成端到端验证。"
    },
    {
      priority: "medium",
      title: "漂移对照升级为指纹级比对（F8）",
      desc: "in_sync 判定增加 fingerprint 比对并新增 key_mismatch 状态，使 listauth --check 真正实现设计承诺的 “Matched tag & key fingerprint”。"
    },
    {
      priority: "low",
      title: "健壮性杂项批量处理（F10-F24）",
      desc: "ff-only 拉取、-z 文件列表、DetectNodeEnv 黑名单化、全局 flag 解析收紧、未知参数告警、配置原子写、.bak 备份等，建议合并为一个 “hardening” 迭代逐项落地。"
    }
  ]
};

const { createApp, ref, computed } = Vue;

createApp({
  setup() {
    const activeTab = ref("requirements");
    const filterSeverity = ref("all");
    const filterCat = ref("all");
    const keyword = ref("");

    const meta = REPORT_DATA.meta;
    const verdict = REPORT_DATA.verdict;
    const tabs = REPORT_DATA.tabs;
    const reqs = REPORT_DATA.reqs;
    const todos = REPORT_DATA.todos;
    const findings = REPORT_DATA.findings;
    const suggestions = REPORT_DATA.suggestions;

    const categories = [...new Set(findings.map(f => f.category))].sort();

    const countBy = (sev) => findings.filter(f => f.severity === sev).length;

    const filteredFindings = computed(() => {
      const kw = keyword.value.trim().toLowerCase();
      return findings.filter(f => {
        if (filterSeverity.value !== "all" && f.severity !== filterSeverity.value) return false;
        if (filterCat.value !== "all" && f.category !== filterCat.value) return false;
        if (kw) {
          const hay = (f.id + " " + f.title + " " + f.desc + " " + f.locations.join(" ") + " " + f.category).toLowerCase();
          if (!hay.includes(kw)) return false;
        }
        return true;
      });
    });

    const badgeClass = (s) => {
      if (s === "✅ 符合") return "ok";
      if (s === "⚠️ 部分符合") return "warn";
      if (s === "❌ 未实现") return "fail";
      return "partial";
    };

    const sevBadge = (s) => "sev-" + s;
    const sevLabel = (s) => ({ critical: "严重", high: "高", medium: "中", low: "低" }[s] || s);

    return {
      meta, verdict, tabs, reqs, todos, findings, suggestions,
      categories, activeTab, filterSeverity, filterCat, keyword,
      filteredFindings, countBy, badgeClass, sevBadge, sevLabel
    };
  }
}).mount("#app");
