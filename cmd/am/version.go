package main

import "fmt"

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func versionSummary() string {
	summary := fmt.Sprintf("am version %s", version)
	if commit != "unknown" || buildDate != "unknown" {
		summary += fmt.Sprintf(" (commit %s, built %s)", commit, buildDate)
	}
	return summary
}
