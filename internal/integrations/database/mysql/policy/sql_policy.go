package policy

import (
	"fmt"
	"strings"
	"unicode"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
)

type Class string

const (
	ClassRead    Class = "read"
	ClassWrite   Class = "write"
	ClassDDL     Class = "ddl"
	ClassUnknown Class = "unknown"
)

func ClassifySQL(sql string) (Class, error) {
	trimmed := strings.TrimSpace(sql)
	if trimmed == "" {
		return ClassUnknown, fmt.Errorf("empty SQL")
	}
	if hasExecutableComment(trimmed) {
		return ClassUnknown, fmt.Errorf("MySQL executable comments are not allowed")
	}
	if hasMultiStatement(trimmed) {
		return ClassUnknown, fmt.Errorf("multi-statement SQL is not allowed")
	}
	keyword, err := leadingKeyword(trimmed)
	if err != nil {
		return ClassUnknown, err
	}
	switch keyword {
	case "select", "table", "values":
		if hasLockingRead(trimmed) {
			return ClassWrite, nil
		}
		if hasSelectInto(trimmed) {
			return ClassDDL, nil
		}
		return ClassRead, nil
	case "explain":
		return ClassRead, nil
	case "show", "describe", "desc":
		return ClassRead, nil
	case "insert", "update", "delete", "replace", "load":
		return ClassWrite, nil
	case "create", "alter", "drop", "truncate", "rename", "grant", "revoke",
		"analyze", "optimize", "repair", "flush", "reset", "purge",
		"install", "uninstall", "kill", "shutdown", "restart",
		"lock", "unlock", "change", "call", "do", "set", "use",
		"start", "begin", "commit", "rollback", "savepoint", "release",
		"xa", "prepare", "execute", "deallocate", "handler":
		return ClassDDL, nil
	case "with":
		return classifyWithStatement(trimmed)
	default:
		return ClassUnknown, fmt.Errorf("unsupported statement type %q", keyword)
	}
}

func classifyWithStatement(sql string) (Class, error) {
	tokens := scanSQLTokens(sql)
	for _, tok := range tokens {
		if tok.punct {
			continue
		}
		switch tok.value {
		case "INSERT", "UPDATE", "DELETE", "REPLACE":
			return ClassWrite, nil
		}
	}
	for _, tok := range tokens {
		if tok.punct || tok.depth != 0 {
			continue
		}
		if tok.value == "SELECT" || tok.value == "EXPLAIN" || tok.value == "TABLE" || tok.value == "VALUES" {
			if hasLockingRead(sql) {
				return ClassWrite, nil
			}
			if hasSelectInto(sql) {
				return ClassDDL, nil
			}
			return ClassRead, nil
		}
	}
	return ClassUnknown, fmt.Errorf("could not classify WITH statement")
}

func leadingKeyword(sql string) (string, error) {
	s := stripLeadingComments(sql)
	i := 0
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	if i >= len(s) {
		return "", fmt.Errorf("empty SQL after comments")
	}
	j := i
	for j < len(s) && (unicode.IsLetter(rune(s[j])) || s[j] == '_') {
		j++
	}
	if j == i {
		return "", fmt.Errorf("expected keyword at start of statement")
	}
	return strings.ToLower(s[i:j]), nil
}

func stripLeadingComments(sql string) string {
	s := strings.TrimSpace(sql)
	for {
		if isDashComment(s, 0) {
			nl := strings.IndexByte(s, '\n')
			if nl < 0 {
				return ""
			}
			s = strings.TrimSpace(s[nl+1:])
			continue
		}
		if strings.HasPrefix(s, "#") {
			nl := strings.IndexByte(s, '\n')
			if nl < 0 {
				return ""
			}
			s = strings.TrimSpace(s[nl+1:])
			continue
		}
		if strings.HasPrefix(s, "/*") && !strings.HasPrefix(s, "/*!") {
			end := strings.Index(s, "*/")
			if end < 0 {
				return s
			}
			s = strings.TrimSpace(s[end+2:])
			continue
		}
		return s
	}
}

func CheckReadAllowed(profile string, allowWrites bool, sql string) error {
	class, err := ClassifySQL(sql)
	if err != nil {
		return apperrors.New(apperrors.KindPolicy, profile, err.Error())
	}
	switch class {
	case ClassRead:
		if err := checkExplainSafe(profile, sql); err != nil {
			return err
		}
		return nil
	case ClassWrite, ClassDDL:
		return policyError(profile, class, allowWrites)
	default:
		return apperrors.New(apperrors.KindPolicy, profile, fmt.Sprintf("statement class %q is not allowed on execute_read_query", class))
	}
}

func CheckWriteAllowed(profile string, allowWrites bool, sql string) error {
	class, err := ClassifySQL(sql)
	if err != nil {
		return apperrors.New(apperrors.KindPolicy, profile, err.Error())
	}
	switch class {
	case ClassDDL:
		return apperrors.New(apperrors.KindPolicy, profile, "DDL statements are not allowed in this version")
	case ClassWrite:
		if !allowWrites {
			return policyError(profile, class, allowWrites)
		}
		return nil
	case ClassRead:
		return apperrors.New(apperrors.KindPolicy, profile, "read statements are not allowed on execute_write_query; use execute_read_query")
	default:
		return apperrors.New(apperrors.KindPolicy, profile, fmt.Sprintf("statement class %q is not allowed", class))
	}
}

func policyError(profile string, class Class, allowWrites bool) *apperrors.Error {
	hint := "this profile is read-only; enable allow_writes for DML"
	if class == ClassDDL {
		hint = "DDL is blocked in this version"
	} else if allowWrites {
		hint = "use execute_write_query for DML"
	}
	return apperrors.New(apperrors.KindPolicy, profile, fmt.Sprintf("blocked %s statement: %s", class, hint))
}

// checkExplainSafe blocks EXPLAIN ANALYZE (which executes the statement in
// MySQL 8+) and classifies the explained statement so non-read targets cannot
// bypass policy.
func checkExplainSafe(profile, sql string) error {
	s := strings.TrimSpace(stripLeadingComments(sql))
	kw, err := leadingKeyword(s)
	if err != nil || kw != "explain" {
		return nil
	}
	rest := strings.TrimSpace(s[len("explain"):])
	target, analyze, forConnection, ok := explainTarget(rest)
	if analyze {
		return apperrors.New(apperrors.KindPolicy, profile, "EXPLAIN ANALYZE is not allowed; it executes the statement")
	}
	if forConnection {
		return nil
	}
	if !ok || target == "" {
		return apperrors.New(apperrors.KindPolicy, profile, "could not determine EXPLAIN target statement")
	}
	innerClass, err := ClassifySQL(target)
	if err != nil {
		return apperrors.New(apperrors.KindPolicy, profile, "could not classify EXPLAIN target: "+err.Error())
	}
	if innerClass != ClassRead {
		return apperrors.New(apperrors.KindPolicy, profile, fmt.Sprintf("EXPLAIN target is %s; only read statements may be explained", innerClass))
	}
	return nil
}

func explainTarget(rest string) (target string, analyze, forConnection, ok bool) {
	fields := strings.Fields(rest)
	for i := 0; i < len(fields); {
		raw := fields[i]
		tok := strings.ToUpper(strings.Trim(raw, ","))
		switch {
		case tok == "ANALYZE" || tok == "ANALYSE":
			return "", true, false, true
		case tok == "EXTENDED" || tok == "PARTITIONS":
			i++
		case strings.HasPrefix(tok, "FORMAT="):
			i++
		case tok == "FORMAT":
			i += 2
		case tok == "FOR" && i+1 < len(fields) && strings.EqualFold(strings.Trim(fields[i+1], ","), "CONNECTION"):
			return "", false, true, true
		default:
			return strings.Join(fields[i:], " "), false, false, true
		}
	}
	return "", false, false, false
}

func hasLockingRead(sql string) bool {
	tokens := scanSQLTokens(sql)
	vals := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if tok.punct {
			continue
		}
		vals = append(vals, tok.value)
	}
	for i := 0; i < len(vals); i++ {
		if vals[i] == "FOR" && i+1 < len(vals) && (vals[i+1] == "UPDATE" || vals[i+1] == "SHARE") {
			return true
		}
		if vals[i] == "LOCK" && i+3 < len(vals) && vals[i+1] == "IN" && vals[i+2] == "SHARE" && vals[i+3] == "MODE" {
			return true
		}
	}
	return false
}

func hasSelectInto(sql string) bool {
	for _, tok := range scanSQLTokens(sql) {
		if !tok.punct && tok.depth == 0 && tok.value == "INTO" {
			return true
		}
	}
	return false
}

func hasExecutableComment(sql string) bool {
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '\'':
			_, i = skipQuoted(sql, i, '\'', true)
		case c == '"':
			_, i = skipQuoted(sql, i, '"', true)
		case c == '`':
			_, i = skipQuoted(sql, i, '`', false)
		case isDashComment(sql, i):
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if i+2 < len(sql) && sql[i+2] == '!' {
				return true
			}
			i = skipBlockComment(sql, i)
		default:
			i++
		}
	}
	return false
}

type sqlToken struct {
	value string
	depth int
	punct bool
}

// scanSQLTokens tokenizes MySQL SQL while skipping comments, string literals,
// and backtick/double-quoted identifiers. It only needs keywords and
// parentheses for policy checks.
func scanSQLTokens(sql string) []sqlToken {
	var out []sqlToken
	depth := 0
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case isSpaceByte(c):
			i++
		case isDashComment(sql, i):
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if i+2 < len(sql) && sql[i+2] == '!' {
				// Executable comments are rejected before scanning; skip the
				// marker if scanning is called from another helper.
				i += 3
			} else {
				i = skipBlockComment(sql, i)
			}
		case c == '\'':
			_, i = skipQuoted(sql, i, '\'', true)
		case c == '"':
			_, i = skipQuoted(sql, i, '"', true)
		case c == '`':
			_, i = skipQuoted(sql, i, '`', false)
		case c == '(':
			out = append(out, sqlToken{value: "(", depth: depth, punct: true})
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			out = append(out, sqlToken{value: ")", depth: depth, punct: true})
			i++
		case c == ';' || c == ',' || c == '.':
			out = append(out, sqlToken{value: string(c), depth: depth, punct: true})
			i++
		case isWordStart(c):
			j := i + 1
			for j < len(sql) && isWordChar(sql[j]) {
				j++
			}
			out = append(out, sqlToken{value: strings.ToUpper(sql[i:j]), depth: depth})
			i = j
		default:
			i++
		}
	}
	return out
}

func isSpaceByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

func isDashComment(sql string, i int) bool {
	if i+1 >= len(sql) || sql[i] != '-' || sql[i+1] != '-' {
		return false
	}
	if i+2 >= len(sql) {
		return true
	}
	next := sql[i+2]
	return isSpaceByte(next) || next < 0x20
}

func isWordStart(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
}

func isWordChar(c byte) bool {
	return isWordStart(c) || (c >= '0' && c <= '9') || c == '$'
}

// skipBlockComment handles MySQL's non-nested /* ... */ comments.
func skipBlockComment(sql string, start int) int {
	end := strings.Index(sql[start+2:], "*/")
	if end < 0 {
		return len(sql)
	}
	return start + 2 + end + 2
}

func skipQuoted(sql string, start int, quote byte, backslash bool) (inner string, end int) {
	i := start + 1
	contentStart := i
	for i < len(sql) {
		if backslash && sql[i] == '\\' && i+1 < len(sql) {
			i += 2
			continue
		}
		if sql[i] == quote {
			if i+1 < len(sql) && sql[i+1] == quote {
				i += 2
				continue
			}
			return sql[contentStart:i], i + 1
		}
		i++
	}
	return sql[contentStart:], len(sql)
}

// stripSQLComments removes -- , # and /* */ comments without touching string
// literals or quoted identifiers.
func stripSQLComments(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case isDashComment(sql, i):
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if i+2 < len(sql) && sql[i+2] == '!' {
				i += 3
				continue
			}
			i = skipBlockComment(sql, i)
			b.WriteByte(' ')
		case c == '\'':
			_, end := skipQuoted(sql, i, '\'', true)
			b.WriteString(sql[i:end])
			i = end
		case c == '"':
			_, end := skipQuoted(sql, i, '"', true)
			b.WriteString(sql[i:end])
			i = end
		case c == '`':
			_, end := skipQuoted(sql, i, '`', false)
			b.WriteString(sql[i:end])
			i = end
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func hasMultiStatement(sql string) bool {
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case isDashComment(sql, i):
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if i+2 < len(sql) && sql[i+2] == '!' {
				return true
			}
			i = skipBlockComment(sql, i)
		case c == '\'':
			_, i = skipQuoted(sql, i, '\'', true)
		case c == '"':
			_, i = skipQuoted(sql, i, '"', true)
		case c == '`':
			_, i = skipQuoted(sql, i, '`', false)
		case c == ';':
			if hasSQLContent(sql[i+1:]) {
				return true
			}
			i++
		default:
			i++
		}
	}
	return false
}

func hasSQLContent(sql string) bool {
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case isSpaceByte(c):
			i++
		case isDashComment(sql, i):
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '#':
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			if i+2 < len(sql) && sql[i+2] == '!' {
				return true
			}
			i = skipBlockComment(sql, i)
		default:
			return true
		}
	}
	return false
}
