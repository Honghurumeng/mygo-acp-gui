package ui

import (
	"strings"
)

// imageSessionTitle replaces attachment-only titles. The agent fallback and
// this package must agree so the same session does not flip between two
// placeholders after a sync.
const imageSessionTitle = "[Image]"

// maxSessionTitleRunes is the most runes a conversation title keeps, its
// ellipsis included. Agents build titles from the first user prompt (pi-acp
// allows 80 runes) or generate their own, and that overflows the sidebar, the
// header and notification subtitles. Cut once at ingestion and store the
// shortened title so every surface agrees; the cut is idempotent so a later
// session/list sync cannot trim it again.
const maxSessionTitleRunes = 15

// limitSessionTitle folds text to one line and cuts it to
// maxSessionTitleRunes, marking the cut with an ellipsis. Runes, not bytes,
// keep CJK and emoji valid UTF-8.
func limitSessionTitle(text string) string {
	text = singleLine(text)
	runes := []rune(text)
	if len(runes) <= maxSessionTitleRunes {
		return text
	}
	return strings.TrimSpace(string(runes[:maxSessionTitleRunes-1])) + "…"
}

// cleanSessionTitle removes attachment paths from an agent-provided title and
// limits its length. Some agents build the title from the first user message;
// when the prompt starts with a pasted image path, the stored title is just
// "/var/folders/.../pi-clipboard-....png". Keep the text after the path, and
// use [Image] when only paths remain.
func cleanSessionTitle(raw string) string {
	text := singleLine(raw)
	if text == "" {
		return ""
	}
	cleaned, hadPaths := stripLeadingAttachmentPaths(text)
	if cleaned != "" {
		return limitSessionTitle(cleaned)
	}
	if hadPaths {
		return imageSessionTitle
	}
	return limitSessionTitle(text)
}

// stripLeadingAttachmentPaths removes whitespace-delimited absolute paths
// from the start of text. It requires at least two slashes and rejects URLs so
// a slash command such as "/name" or "https://..." stays intact.
func stripLeadingAttachmentPaths(text string) (string, bool) {
	text = strings.TrimSpace(text)
	hadPaths := false
	for text != "" {
		token := text
		if index := strings.IndexByte(text, ' '); index >= 0 {
			token = text[:index]
		}
		if !looksLikeAttachmentPath(token) {
			return text, hadPaths
		}
		hadPaths = true
		text = strings.TrimSpace(strings.TrimPrefix(text, token))
	}
	return "", hadPaths
}

func looksLikeAttachmentPath(token string) bool {
	if token == "" || strings.Contains(token, "://") {
		return false
	}
	if !strings.HasPrefix(token, "/") && !strings.HasPrefix(token, "~/") {
		return false
	}
	return strings.Count(token, "/") >= 2
}
