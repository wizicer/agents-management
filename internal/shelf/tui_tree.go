package shelf

import (
	"path/filepath"
	"sort"
	"strings"
)

// tuiRow 表示 Shelf / Scan 视图中的一行（可能是可展开分组节点，也可能是具体文件条目）
type tuiRow struct {
	IsGroup   bool
	GroupID   string
	Label     string
	Count     int
	Depth     int
	Expanded  bool
	Item      *ShelfItem
	Candidate *ScanCandidate
}

// isHiddenPath 判断路径中是否包含以 '.' 开头的隐藏文件或隐藏目录
func isHiddenPath(p string) bool {
	norm := filepath.ToSlash(strings.TrimSpace(p))
	if norm == "" {
		return false
	}
	for _, seg := range strings.Split(norm, "/") {
		if len(seg) > 1 && strings.HasPrefix(seg, ".") && seg != ".." {
			return true
		}
	}
	return false
}

func filterItemsByVisibility(items []ShelfItem, showHidden bool) []ShelfItem {
	if showHidden {
		return items
	}
	var out []ShelfItem
	for _, it := range items {
		if isHiddenPath(it.Name) || isHiddenPath(it.SourceRelPath) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func filterCandidatesByVisibility(cands []ScanCandidate, showHidden bool) []ScanCandidate {
	if showHidden {
		return cands
	}
	var out []ScanCandidate
	for _, c := range cands {
		if isHiddenPath(c.SourceRelPath) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func filterItemsByType(items []ShelfItem, typeFilter ItemType) []ShelfItem {
	if typeFilter == "" {
		return items
	}
	var out []ShelfItem
	for _, it := range items {
		if it.Type == typeFilter {
			out = append(out, it)
		}
	}
	return out
}

func filterCandidatesByType(cands []ScanCandidate, typeFilter ItemType) []ScanCandidate {
	if typeFilter == "" {
		return cands
	}
	var out []ScanCandidate
	for _, c := range cands {
		if c.Type == typeFilter {
			out = append(out, c)
		}
	}
	return out
}

func countItemsByType(items []ShelfItem) map[ItemType]int {
	counts := map[ItemType]int{}
	for _, it := range items {
		counts[it.Type]++
	}
	return counts
}

func countCandidatesByType(cands []ScanCandidate) map[ItemType]int {
	counts := map[ItemType]int{}
	for _, c := range cands {
		counts[c.Type]++
	}
	return counts
}

func buildShelfRows(items []ShelfItem, typeFilter ItemType, treeMode bool, expanded map[string]bool) []tuiRow {
	filtered := filterItemsByType(items, typeFilter)
	if !treeMode {
		rows := make([]tuiRow, 0, len(filtered))
		for i := range filtered {
			it := filtered[i]
			rows = append(rows, tuiRow{Item: &it})
		}
		return rows
	}

	if typeFilter != "" {
		return buildShelfRepoGroups(filtered, "shelf:"+string(typeFilter), 0, expanded)
	}

	var rows []tuiRow
	for _, t := range []ItemType{TypeMD, TypePDF, TypeSite} {
		sub := filterItemsByType(filtered, t)
		if len(sub) == 0 {
			continue
		}
		gid := "shelf:type:" + string(t)
		exp := expanded[gid]
		rows = append(rows, tuiRow{
			IsGroup:  true,
			GroupID:  gid,
			Label:    string(t) + "/",
			Count:    len(sub),
			Depth:    0,
			Expanded: exp,
		})
		if exp {
			rows = append(rows, buildShelfRepoGroups(sub, gid, 1, expanded)...)
		}
	}
	return rows
}

func buildShelfRepoGroups(items []ShelfItem, prefix string, depth int, expanded map[string]bool) []tuiRow {
	byRepo := make(map[string][]ShelfItem)
	for _, it := range items {
		byRepo[it.RepoRelPath] = append(byRepo[it.RepoRelPath], it)
	}
	repos := make([]string, 0, len(byRepo))
	for r := range byRepo {
		repos = append(repos, r)
	}
	sort.Strings(repos)

	// 若该分类下仅有一个仓库，直接展示文件条目避免多余嵌套
	if len(repos) <= 1 {
		rows := make([]tuiRow, 0, len(items))
		for i := range items {
			it := items[i]
			rows = append(rows, tuiRow{Depth: depth, Item: &it})
		}
		return rows
	}

	var rows []tuiRow
	for _, repo := range repos {
		sub := byRepo[repo]
		gid := prefix + ":repo:" + repo
		exp := expanded[gid]
		rows = append(rows, tuiRow{
			IsGroup:  true,
			GroupID:  gid,
			Label:    repo,
			Count:    len(sub),
			Depth:    depth,
			Expanded: exp,
		})
		if exp {
			for i := range sub {
				it := sub[i]
				rows = append(rows, tuiRow{Depth: depth + 1, Item: &it})
			}
		}
	}
	return rows
}

func buildScanRows(cands []ScanCandidate, typeFilter ItemType, treeMode bool, expanded map[string]bool) []tuiRow {
	filtered := filterCandidatesByType(cands, typeFilter)
	if !treeMode {
		rows := make([]tuiRow, 0, len(filtered))
		for i := range filtered {
			c := filtered[i]
			rows = append(rows, tuiRow{Candidate: &c})
		}
		return rows
	}

	if typeFilter != "" {
		return buildScanDirGroups(filtered, "scan:"+string(typeFilter), 0, expanded)
	}

	var rows []tuiRow
	for _, t := range []ItemType{TypeMD, TypePDF, TypeSite} {
		sub := filterCandidatesByType(filtered, t)
		if len(sub) == 0 {
			continue
		}
		gid := "scan:type:" + string(t)
		exp := expanded[gid]
		rows = append(rows, tuiRow{
			IsGroup:  true,
			GroupID:  gid,
			Label:    string(t) + "/",
			Count:    len(sub),
			Depth:    0,
			Expanded: exp,
		})
		if exp {
			rows = append(rows, buildScanDirGroups(sub, gid, 1, expanded)...)
		}
	}
	return rows
}

func buildScanDirGroups(cands []ScanCandidate, prefix string, depth int, expanded map[string]bool) []tuiRow {
	byDir := make(map[string][]ScanCandidate)
	for _, c := range cands {
		dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(c.SourceRelPath)))
		byDir[dir] = append(byDir[dir], c)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)

	if len(dirs) <= 1 {
		rows := make([]tuiRow, 0, len(cands))
		for i := range cands {
			c := cands[i]
			rows = append(rows, tuiRow{Depth: depth, Candidate: &c})
		}
		return rows
	}

	var rows []tuiRow
	for _, dir := range dirs {
		sub := byDir[dir]
		gid := prefix + ":dir:" + dir
		exp := expanded[gid]
		label := dir + "/"
		if dir == "." {
			label = "./"
		}
		rows = append(rows, tuiRow{
			IsGroup:  true,
			GroupID:  gid,
			Label:    label,
			Count:    len(sub),
			Depth:    depth,
			Expanded: exp,
		})
		if exp {
			for i := range sub {
				c := sub[i]
				rows = append(rows, tuiRow{Depth: depth + 1, Candidate: &c})
			}
		}
	}
	return rows
}
