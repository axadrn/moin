package terminal

import (
	"strings"
	"unicode/utf8"
)

type escapeKind uint8

const (
	escapeDrop escapeKind = iota
	escapeSGR
	escapeLinkOpen
	escapeLinkClose
)

func Sanitize(text string) string {
	return cleanText(text, false)
}

func cleanStyled(text string) string {
	return cleanText(text, true)
}

func cleanText(text string, keepStyled bool) string {
	var out strings.Builder
	out.Grow(len(text))
	var openLink bool
	for i := 0; i < len(text); {
		i = cleanStep(&out, text, i, keepStyled, &openLink)
	}
	if openLink {
		out.WriteString("\x1b]8;;\x1b\\")
	}
	return out.String()
}

func cleanStep(out *strings.Builder, text string, i int, keepStyled bool, openLink *bool) int {
	b := text[i]
	if b == '\x1b' {
		end, kind := skipEscape(text, i)
		if keepStyled && shouldKeepEscape(kind, openLink) {
			out.WriteString(text[i:end])
		}
		return end
	}
	if b == '\t' {
		out.WriteString("    ")
		return i + 1
	}
	if b < 0x20 || b == 0x7f {
		return i + 1
	}
	if b < 0x80 {
		out.WriteByte(b)
		return i + 1
	}
	r, size := utf8.DecodeRuneInString(text[i:])
	if r == utf8.RuneError && size == 1 {
		return skipRawC1(text, i)
	}
	if r >= 0x80 && r <= 0x9f {
		return skipUTF8C1(text, i, r, size)
	}
	out.WriteString(text[i : i+size])
	return i + size
}

func shouldKeepEscape(kind escapeKind, openLink *bool) bool {
	switch kind {
	case escapeSGR:
		return true
	case escapeLinkOpen:
		*openLink = true
		return true
	case escapeLinkClose:
		if !*openLink {
			return false
		}
		*openLink = false
		return true
	default:
		return false
	}
}

func skipEscape(s string, i int) (int, escapeKind) {
	if i+1 >= len(s) {
		return i + 1, escapeDrop
	}
	switch s[i+1] {
	case '[':
		return skipCSI(s, i+2)
	case ']':
		end := skipStringSeq(s, i+2, true)
		return end, classifyOSC8(s[i:end])
	case 'P', 'X', '^', '_':
		return skipStringSeq(s, i+2, false), escapeDrop
	default:
		return skipEscFinal(s, i+1), escapeDrop
	}
}

func skipCSI(s string, i int) (int, escapeKind) {
	start := i
	for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	paramEnd := i
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i >= len(s) {
		return len(s), escapeDrop
	}
	final := s[i]
	if final >= 0x40 && final <= 0x7e {
		if final == 'm' && paramEnd == i && isSGRParams(s[start:paramEnd]) {
			return i + 1, escapeSGR
		}
		return i + 1, escapeDrop
	}
	return i, escapeDrop
}

func isSGRParams(params string) bool {
	for i := range len(params) {
		b := params[i]
		if (b < '0' || b > '9') && b != ';' && b != ':' {
			return false
		}
	}
	return true
}

func classifyOSC8(seq string) escapeKind {
	body, ok := stripOSCFrame(seq)
	if !ok {
		return escapeDrop
	}
	rest, ok := strings.CutPrefix(body, "8;")
	if !ok {
		return escapeDrop
	}
	params, target, ok := strings.Cut(rest, ";")
	if !ok {
		return escapeDrop
	}
	if target == "" {
		if params == "" {
			return escapeLinkClose
		}
		return escapeDrop
	}
	if !isSafeOSC8Params(params) || !isSafeOSC8URL(target) {
		return escapeDrop
	}
	return escapeLinkOpen
}

func stripOSCFrame(seq string) (string, bool) {
	body, ok := strings.CutPrefix(seq, "\x1b]")
	if !ok {
		return "", false
	}
	if trimmed, ok := strings.CutSuffix(body, "\x1b\\"); ok {
		return trimmed, true
	}
	if trimmed, ok := strings.CutSuffix(body, "\x07"); ok {
		return trimmed, true
	}
	return "", false
}

func isSafeOSC8Params(params string) bool {
	for i := range len(params) {
		b := params[i]
		if b <= 0x20 || b >= 0x7f || b == '"' || b == '\'' || b == ';' || b == '\\' {
			return false
		}
	}
	return true
}

func isSafeOSC8URL(target string) bool {
	rest, ok := strings.CutPrefix(target, "https://")
	if !ok {
		rest, ok = strings.CutPrefix(target, "http://")
	}
	if !ok || rest == "" {
		return false
	}
	for _, r := range target {
		if r <= 0x20 || r == 0x7f || r == '"' || r == '\'' || r == '\\' || (r >= 0x80 && r <= 0x9f) || r == utf8.RuneError {
			return false
		}
	}
	return true
}

func skipStringSeq(s string, i int, allowBEL bool) int {
	for i < len(s) {
		b := s[i]
		if allowBEL && b == '\x07' {
			return i + 1
		}
		if b == '\x1b' && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		if b < 0x80 {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\u009c' {
			return i + size
		}
		i += size
	}
	return len(s)
}

func skipEscFinal(s string, i int) int {
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x30 && s[i] <= 0x7e {
		return i + 1
	}
	return i
}

func skipRawC1(s string, i int) int {
	switch s[i] {
	case 0x9b:
		end, _ := skipCSI(s, i+1)
		return end
	case 0x9d:
		return skipStringSeq(s, i+1, true)
	case 0x90, 0x98, 0x9e, 0x9f:
		return skipStringSeq(s, i+1, false)
	default:
		return i + 1
	}
}

func skipUTF8C1(s string, i int, r rune, size int) int {
	switch r {
	case 0x9b:
		end, _ := skipCSI(s, i+size)
		return end
	case 0x9d:
		return skipStringSeq(s, i+size, true)
	case 0x90, 0x98, 0x9e, 0x9f:
		return skipStringSeq(s, i+size, false)
	default:
		return i + size
	}
}
