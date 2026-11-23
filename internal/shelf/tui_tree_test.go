package shelf

import "testing"

func TestTUITree_FilterAndExpandCollapse(t *testing.T) {
	items := []ShelfItem{
		{Name: "doc1", Type: TypeMD, RepoRelPath: "repo-a", SourceRelPath: "doc1.md"},
		{Name: "doc2", Type: TypeMD, RepoRelPath: "repo-b", SourceRelPath: "doc2.md"},
		{Name: "rep1", Type: TypePDF, RepoRelPath: "repo-a", SourceRelPath: "rep1.pdf"},
		{Name: "web1", Type: TypeSite, RepoRelPath: "repo-a", SourceRelPath: "dist"},
	}

	// Flat mode
	flat := buildShelfRows(items, "", false, map[string]bool{})
	if len(flat) != 4 {
		t.Fatalf("expected 4 flat rows, got %d", len(flat))
	}

	// Filtered by md in flat mode
	mdFlat := buildShelfRows(items, TypeMD, false, map[string]bool{})
	if len(mdFlat) != 2 {
		t.Fatalf("expected 2 md rows, got %d", len(mdFlat))
	}

	// Tree mode collapsed: 3 top-level type groups (md, pdf, site)
	expanded := map[string]bool{}
	treeCollapsed := buildShelfRows(items, "", true, expanded)
	if len(treeCollapsed) != 3 {
		t.Fatalf("expected 3 collapsed type groups, got %d", len(treeCollapsed))
	}
	if !treeCollapsed[0].IsGroup || treeCollapsed[0].Label != "md/" || treeCollapsed[0].Count != 2 {
		t.Fatalf("unexpected first group: %+v", treeCollapsed[0])
	}

	// Expand md/ -> reveals 2 repo groups (repo-a, repo-b)
	expanded["shelf:type:md"] = true
	treeExpandedMD := buildShelfRows(items, "", true, expanded)
	if len(treeExpandedMD) != 5 {
		t.Fatalf("expected 5 rows after expanding md/ (3 types + 2 repos), got %d", len(treeExpandedMD))
	}

	// Expand repo-a under md/ -> reveals doc1
	expanded["shelf:type:md:repo:repo-a"] = true
	treeExpandedRepo := buildShelfRows(items, "", true, expanded)
	if len(treeExpandedRepo) != 6 {
		t.Fatalf("expected 6 rows after expanding repo-a, got %d", len(treeExpandedRepo))
	}
	if treeExpandedRepo[2].Item == nil || treeExpandedRepo[2].Item.Name != "doc1" {
		t.Fatalf("expected doc1 under repo-a, got %+v", treeExpandedRepo[2])
	}
}

func TestScanTree_DirectoryGrouping(t *testing.T) {
	cands := []ScanCandidate{
		{SourceRelPath: "README.md", Type: TypeMD},
		{SourceRelPath: "docs/a.md", Type: TypeMD},
		{SourceRelPath: "docs/b.md", Type: TypeMD},
	}

	expanded := map[string]bool{}
	rows := buildScanRows(cands, TypeMD, true, expanded)
	if len(rows) != 2 {
		t.Fatalf("expected 2 dir groups (./ and docs/), got %d", len(rows))
	}
	expanded["scan:md:dir:docs"] = true
	rows = buildScanRows(cands, TypeMD, true, expanded)
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows after expanding docs/, got %d", len(rows))
	}
}

func TestHiddenDotPathFiltering(t *testing.T) {
	if !isHiddenPath(".github/README.md") || !isHiddenPath("docs/.secret.md") || !isHiddenPath(".hidden") {
		t.Fatal("expected dot-prefixed paths to be detected as hidden")
	}
	if isHiddenPath("docs/README.md") || isHiddenPath("./README.md") {
		t.Fatal("expected normal paths not to be detected as hidden")
	}

	cands := []ScanCandidate{
		{SourceRelPath: "README.md", Type: TypeMD},
		{SourceRelPath: ".github/PULL_REQUEST_TEMPLATE.md", Type: TypeMD},
		{SourceRelPath: "docs/.draft.md", Type: TypeMD},
	}
	if got := filterCandidatesByVisibility(cands, false); len(got) != 1 || got[0].SourceRelPath != "README.md" {
		t.Fatalf("expected only README.md when showHidden=false, got %+v", got)
	}
	if got := filterCandidatesByVisibility(cands, true); len(got) != 3 {
		t.Fatalf("expected all 3 when showHidden=true, got %d", len(got))
	}
}
