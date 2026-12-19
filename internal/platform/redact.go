package platform

import (
	"regexp"
	"strings"
)

// QueryTextMode controls whether/how query text is persisted.
type QueryTextMode string

const (
	QueryTextFull     QueryTextMode = "full"
	QueryTextRedacted QueryTextMode = "redacted"
	QueryTextDisabled QueryTextMode = "disabled"
)

var (
	reURLPassword = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^:/@\s]+:)[^@\s]+@`)
	rePasswordLit = regexp.MustCompile(`(?i)(password\s*(?:=|to)\s*)'[^']*'`)
	reSecretKV    = regexp.MustCompile(`(?i)((?:secret|token|api[_-]?key|password)\s*=\s*)'[^']*'`)
)

// RedactQueryText applies the configured policy and returns the text to store
// plus whether redaction changed/removed text.
func RedactQueryText(sql string, mode QueryTextMode) (text *string, applied bool) {
	switch mode {
	case QueryTextDisabled:
		return nil, false
	case QueryTextRedacted:
		out := NormalizeSQL(sql)
		out = replaceLiteralsForDisplay(out)
		return &out, true
	default:
		out := reURLPassword.ReplaceAllString(sql, `${1}***@`)
		out = rePasswordLit.ReplaceAllString(out, `${1}'***'`)
		out = reSecretKV.ReplaceAllString(out, `${1}'***'`)
		applied = out != sql
		return &out, applied
	}
}

func replaceLiteralsForDisplay(sql string) string {
	// NormalizeSQL has already replaced literals with "?".
	if sql == "" {
		return sql
	}
	var b strings.Builder
	for _, r := range sql {
		if r == '?' {
			b.WriteString("'?'")
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
