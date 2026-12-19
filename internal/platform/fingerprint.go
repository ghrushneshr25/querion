package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// FingerprintSQL returns a deterministic SHA-256 hex fingerprint of the SQL
// structure: literals/comments/parameters are removed and whitespace normalized.
func FingerprintSQL(sql string) string {
	norm := NormalizeSQL(sql)
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// FingerprintOperation returns a fingerprint for non-SQL database operations.
func FingerprintOperation(op string, parts ...string) string {
	key := op
	for _, p := range parts {
		key += "\x00" + p
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// NormalizeSQL strips comments, replaces literals and parameter placeholders
// with '?', case-folds unquoted tokens and collapses whitespace.
func NormalizeSQL(sql string) string {
	var out strings.Builder
	i := 0
	n := len(sql)
	lastSpace := true
	writeSpace := func() {
		if !lastSpace {
			out.WriteByte(' ')
			lastSpace = true
		}
	}
	writeToken := func(s string) {
		if s == "" {
			return
		}
		out.WriteString(s)
		lastSpace = false
	}
	for i < n {
		c := sql[i]
		// line comment
		if c == '-' && i+1 < n && sql[i+1] == '-' {
			for i < n && sql[i] != '\n' {
				i++
			}
			continue
		}
		// block comment
		if c == '/' && i+1 < n && sql[i+1] == '*' {
			i += 2
			for i+1 < n && !(sql[i] == '*' && sql[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			writeSpace()
			continue
		}
		// single-quoted string (with doubled quote escapes) or E'...'
		if c == '\'' || ((c == 'e' || c == 'E') && i+1 < n && sql[i+1] == '\'') {
			if c != '\'' {
				i++
			}
			i++
			for i < n {
				if sql[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			writeToken("?")
			continue
		}
		// dollar-quoted string
		if c == '$' {
			if tag, ok := dollarTag(sql[i:]); ok {
				end := strings.Index(sql[i+len(tag):], tag)
				if end >= 0 {
					i += len(tag) + end + len(tag)
				} else {
					i = n
				}
				writeToken("?")
				continue
			}
			// positional parameter $1
			j := i + 1
			for j < n && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
			if j > i+1 {
				i = j
				writeToken("?")
				continue
			}
		}
		// double-quoted identifier
		if c == '"' {
			start := i
			i++
			for i < n {
				if sql[i] == '"' {
					if i+1 < n && sql[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			writeToken(sql[start:i])
			continue
		}
		// numeric literal
		if c >= '0' && c <= '9' {
			for i < n && ((sql[i] >= '0' && sql[i] <= '9') || sql[i] == '.' || sql[i] == 'x' || sql[i] == 'X' ||
				(sql[i] >= 'a' && sql[i] <= 'f') || (sql[i] >= 'A' && sql[i] <= 'F')) {
				i++
			}
			writeToken("?")
			continue
		}
		// whitespace
		if unicode.IsSpace(rune(c)) {
			writeSpace()
			i++
			continue
		}
		// identifier/keyword
		if unicode.IsLetter(rune(c)) || c == '_' {
			start := i
			for i < n && (unicode.IsLetter(rune(sql[i])) || unicode.IsDigit(rune(sql[i])) || sql[i] == '_' || sql[i] == '$') {
				i++
			}
			writeToken(strings.ToLower(sql[start:i]))
			continue
		}
		// punctuation
		writeToken(string(c))
		i++
	}
	if lastSpace && out.Len() > 0 {
		// trailing spaces were never written
	}
	return strings.TrimSpace(out.String())
}

func dollarTag(s string) (string, bool) {
	if len(s) == 0 || s[0] != '$' {
		return "", false
	}
	j := 1
	for j < len(s) && (unicode.IsLetter(rune(s[j])) || unicode.IsDigit(rune(s[j])) || s[j] == '_') {
		j++
	}
	if j < len(s) && s[j] == '$' {
		return s[:j+1], true
	}
	return "", false
}
