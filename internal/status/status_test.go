package status

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNodeStatusReportJSON(t *testing.T) {
	rep := &NodeStatusReport{
		Node:            "node-a",
		IsDefaultNode:   true,
		RemotePath:      "~/Works/repo",
		RemoteOS:        "POSIX",
		Online:          true,
		WorkspaceExists: true,
		LocalBranch:     "main",
		RemoteBranch:    "main",
		LocalHead:       "1234567",
		RemoteHead:      "1234567",
		UpstreamState:   "in_sync",
		RelationSummary: "Identical revision",
		AuthTrust:       "registered in local ledger",
		Suggestion:      "Everything up to date with node-a.",
	}

	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	str := string(data)
	if !strings.Contains(str, `"node": "node-a"`) && !strings.Contains(str, `"node":"node-a"`) {
		t.Errorf("expected node in json: %s", str)
	}
	if !strings.Contains(str, `"upstream_state": "in_sync"`) && !strings.Contains(str, `"upstream_state":"in_sync"`) {
		t.Errorf("expected in_sync in json: %s", str)
	}
}

func TestStatusOptions(t *testing.T) {
	opts := StatusOptions{
		TargetNode: "node-b",
		AllNodes:   true,
		JSON:       true,
	}

	if opts.TargetNode != "node-b" || !opts.AllNodes || !opts.JSON {
		t.Errorf("unexpected options: %+v", opts)
	}
}
