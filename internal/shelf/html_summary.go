package shelf

import (
	"html"
	"path/filepath"
	"regexp"
	"strings"
)

const defaultHTMLSummaryLen = 200

var (
	reHTMLTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reMetaDesc1   = regexp.MustCompile(`(?is)<meta[^>]+name=["']description["'][^>]+content=["'](.*?)["']`)
	reMetaDesc2   = regexp.MustCompile(`(?is)<meta[^>]+content=["'](.*?)["'][^>]+name=["']description["']`)
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reHTMLTag     = regexp.MustCompile(`(?s)<[^>]+>`)
)

// ExtractHTMLSummary extracts a title and summary from HTML.
func ExtractHTMLSummary(raw, fallbackRelPath string, summaryLen int) (string, string) {
	if summaryLen <= 0 {
		summaryLen = defaultHTMLSummaryLen
	}
	title := ""
	if m := reHTMLTitle.FindStringSubmatch(raw); len(m) > 1 {
		title = strings.Join(strings.Fields(html.UnescapeString(reHTMLTag.ReplaceAllString(m[1], ""))), " ")
	}
	if title == "" {
		base := filepath.Base(fallbackRelPath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	desc := ""
	if m := reMetaDesc1.FindStringSubmatch(raw); len(m) > 1 {
		desc = strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
	} else if m := reMetaDesc2.FindStringSubmatch(raw); len(m) > 1 {
		desc = strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
	}

	if len([]rune(desc)) < summaryLen {
		bodyRaw := raw
		bodyClean := reScriptStyle.ReplaceAllString(bodyRaw, " ")
		bodyClean = reHTMLTag.ReplaceAllString(bodyClean, " ")
		bodyClean = strings.Join(strings.Fields(html.UnescapeString(bodyClean)), " ")
		if desc == "" {
			desc = bodyClean
		} else if bodyClean != "" && !strings.Contains(bodyClean, desc) {
			desc = desc + " — " + bodyClean
		}
	}

	return title, truncateRunes(desc, summaryLen)
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}
