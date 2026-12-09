package lyrics

import (
	"fmt"
	"strings"
)

// Serialize writes a document as one canonical extended-LRC string and is the
// reverse of Parse. A timed line is `[mm:ss.cc]text`, a line with words
// carries its word block right after it, and an untimed document becomes
// plain text. Fetched sheets are saved in this exact shape, so a restart reads
// them through the sidecar loader.
func Serialize(doc *Document) string {
	if doc == nil || len(doc.Lines) == 0 {
		return ""
	}

	var b strings.Builder
	if doc.Provider != "" {
		b.WriteString(providerTagPrefix + strings.ToLower(strings.TrimSpace(doc.Provider)) + "]\n")
	}
	if doc.Language != "" {
		b.WriteString(langTagPrefix + strings.TrimSpace(doc.Language) + "]\n")
	}
	if doc.Unison != nil {
		if doc.Unison.VideoID != "" {
			b.WriteString(unisonVideoTagPrefix + strings.TrimSpace(doc.Unison.VideoID) + "]\n")
		}
		if doc.Unison.Submitter != "" {
			b.WriteString(unisonSubmitterTagPrefix + sanitizeHeaderVal(doc.Unison.Submitter) + "]\n")
		}
		if doc.Unison.SubmitterKey != "" {
			b.WriteString(unisonSubmitterKeyPrefix + strings.TrimSpace(doc.Unison.SubmitterKey) + "]\n")
		}
	}

	for _, line := range doc.Lines {
		if !doc.Synced || line.TimeMs < 0 {
			b.WriteString(line.Text)
			b.WriteByte('\n')

			continue
		}
		b.WriteString(formatTime(line.TimeMs))
		b.WriteString(line.Text)
		b.WriteByte('\n')
		if len(line.Words) > 0 {
			writeWordBlock(&b, "<", line.Words)
		}
		if line.Agent != "" {
			b.WriteString("<agent:")
			b.WriteString(sanitizeInlineVal(line.Agent))
			b.WriteString(">\n")
		}
		if line.Background != nil && line.Background.Text != "" {
			b.WriteString("<bg:")
			b.WriteString(sanitizeInlineVal(line.Background.Text))
			b.WriteString(">\n")
			if len(line.Background.Words) > 0 {
				writeWordBlock(&b, "<bgw:", line.Background.Words)
			}
		}
		if line.Translation != "" {
			if line.TranslationLang != "" {
				b.WriteString("<tr:")
				b.WriteString(sanitizeInlineVal(line.TranslationLang))
				b.WriteByte(':')
				b.WriteString(sanitizeInlineVal(line.Translation))
				b.WriteString(">\n")
			} else {
				b.WriteString(formatTime(line.TimeMs))
				b.WriteString(line.Translation)
				b.WriteByte('\n')
			}
		}
	}

	return strings.TrimSpace(b.String())
}

func writeWordBlock(b *strings.Builder, prefix string, words []Word) {
	b.WriteString(prefix)
	for i, w := range words {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString(w.Text)
		fmt.Fprintf(b, ":%.3f:%.3f", float64(w.StartMs)/1000, float64(w.EndMs)/1000)
	}
	b.WriteString(">\n")
}

func sanitizeHeaderVal(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", "]", ")").Replace(s)
	return strings.TrimSpace(s)
}

func sanitizeInlineVal(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", ">", "").Replace(s)
	return strings.TrimSpace(s)
}

// formatTime is the `[mm:ss.cc]` prefix the parser and every LRC reader know.
func formatTime(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	m := ms / 60000
	s := (ms % 60000) / 1000
	c := (ms % 1000) / 10

	return fmt.Sprintf("[%02d:%02d.%02d]", m, s, c)
}

// Quality scores a raw payload before any parsing, on the string itself: 0 no
// content, 1 plain text, 2 line-synced LRC, 3 word-synced. The chain prefers
// the number, not the provider that produced it.
func Quality(raw string) int {
	src := strings.TrimSpace(raw)
	if src == "" {
		return 0
	}
	if hasWords(src) {
		return 3
	}
	if timestamp.MatchString(src) {
		return 2
	}

	return 1
}

// hasWords reports whether string carries word timing: a continuation block
// `<text:startSec:endSec|...>` (or `<bgw:...>`) or an inline rich sync with `<mm:ss.xx>` tags.
func hasWords(src string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		raw := strings.TrimSpace(line)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "<agent:") || strings.HasPrefix(raw, "<bg:") || strings.HasPrefix(raw, "<tr:") {
			continue
		}
		if strings.HasPrefix(raw, "<bgw:") || wordBlockLine.MatchString(raw) {
			return true
		}
		if strings.ContainsRune(raw, '<') && wordTagTime.MatchString(raw) {
			return true
		}
	}

	return false
}
