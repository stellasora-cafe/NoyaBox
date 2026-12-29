// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const maxReleaseNotes = 2048

// Only the verified update supplies a target. The GitHub response can
// contribute text, never a version, action, download or navigation URL.
func fetchReleaseNotes(ctx context.Context, client *http.Client, tag string) string {
	if !strings.HasPrefix(tag, "v") || !stableTag.MatchString(tag) {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Published  string `json:"published_at"`
		Body       string `json:"body"`
	}
	if !fetchToolboxJSON(ctx, &c, toolboxGitHubReleases+"/tags/"+tag, &release) ||
		release.Tag != tag || release.Draft || release.Prerelease || release.Published == "" {
		return ""
	}
	return releaseNotesText(release.Body)
}

// Display simple Markdown lists as native text. No HTML, images or link actions.
func releaseNotesText(body string) string {
	body = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, body)
	var text strings.Builder
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, "**", ""))
		if prefix, title, ok := strings.Cut(line, " "); ok && strings.Trim(prefix, "#") == "" {
			line = strings.TrimSpace(title)
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ ") {
			line = "• " + strings.TrimSpace(line[2:])
		}
		if text.Len() != 0 {
			text.WriteByte('\n')
		}
		text.WriteString(line)
		if text.Len() > 4*maxReleaseNotes {
			break
		}
	}
	runes := []rune(text.String())
	if len(runes) > maxReleaseNotes {
		return string(runes[:maxReleaseNotes-1]) + "…"
	}
	return string(runes)
}
