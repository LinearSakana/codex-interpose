package strategy

import (
	"regexp"
	"strings"
)

func init() { registerCached("md_slim", each(slimMarkdown)) }

const badgeURL = `https?://(?:img\.shields\.io|badge\.fury\.io|badgen\.net|codecov\.io|coveralls\.io|travis-ci\.(?:com|org)|circleci\.com)/[^)\s]*`
const badgeImage = `!\[[^\]\n]*\]\(` + badgeURL + `\)`

var badge = regexp.MustCompile(`(?i)\[` + badgeImage + `\]\([^)\n]*\)|` + badgeImage)
var comment = regexp.MustCompile(`(?s)<!--.*?-->`)
var badgeDefinition = regexp.MustCompile(`(?im)^\[([^\]\r\n]+)\]:[ \t]+` + badgeURL + `[ \t]*\r?(?:\n|$)`)
var linkedImage = regexp.MustCompile(`\[!\[([^\]\n]+)\]\]\[[^\]\n]+\]`)
var mdLabel = regexp.MustCompile(`\[([^\[\]\n]+)\]`)

func trimBadges(text string) string {
	text = badge.ReplaceAllString(text, "")
	defs := map[string]bool{}
	for _, m := range badgeDefinition.FindAllStringSubmatch(text, -1) {
		defs[m[1]] = true
	}
	if len(defs) == 0 {
		return text
	}
	removed := map[string]bool{}
	text = linkedImage.ReplaceAllStringFunc(text, func(link string) string {
		label := linkedImage.FindStringSubmatch(link)[1]
		if !defs[label] {
			return link
		}
		removed[label] = true
		return ""
	})
	counts := map[string]int{}
	for _, m := range mdLabel.FindAllStringSubmatch(text, -1) {
		counts[m[1]]++
	}
	return badgeDefinition.ReplaceAllStringFunc(text, func(def string) string {
		label := badgeDefinition.FindStringSubmatch(def)[1]
		if removed[label] && counts[label] == 1 {
			return ""
		}
		return def
	})
}

func slimMarkdown(m Meta, s string) (string, string) {
	if len(m.Tools) > 1 && !webMode.MatchString(m.Source) {
		return s, ""
	}
	if kind := literalKind(s); kind != "" && (kind != "fenced code or diff" || !strings.Contains(s, "\x60\x60\x60")) {
		return s, kind
	}
	if strings.HasPrefix(strings.TrimSpace(s), "<") && !strings.HasPrefix(strings.TrimSpace(s), "<!--") {
		return s, ""
	}
	var out, prose strings.Builder
	flush := func() {
		text := trimBadges(prose.String())
		text = comment.ReplaceAllString(text, "")
		blanks := 0
		for line := range strings.SplitAfterSeq(text, "\n") {
			if strings.TrimSpace(line) == "" {
				blanks++
				if blanks > 2 {
					continue
				}
			} else {
				blanks = 0
			}
			out.WriteString(line)
		}
		prose.Reset()
	}
	fence := ""
	for line := range strings.SplitAfterSeq(s, "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			out.WriteString(line)
			if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "\x60\x60\x60") || strings.HasPrefix(t, "~~~") {
			fence = t[:len(t)-len(strings.TrimLeft(t, t[:1]))]
		}
		if fence != "" || strings.Contains(line, "\x60") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			flush()
			out.WriteString(line)
		} else {
			prose.WriteString(line)
		}
	}
	flush()
	if strings.TrimSpace(out.String()) == "" || out.Len() >= len(s) {
		return s, ""
	}
	return out.String(), "Markdown noise"
}
