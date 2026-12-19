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
	if hasMultiStatement(trimmed) {
		return ClassUnknown, fmt.Errorf("multi-statement SQL is not allowed")
	}
	keyword, err := leadingKeyword(trimmed)
	if err != nil {
		return ClassUnknown, err
	}
	switch keyword {
	case "select":
		if hasForUpdateOrShare(trimmed) {
			return ClassWrite, nil
		}
		if hasSelectInto(trimmed) {
			return ClassDDL, nil
		}
		return ClassRead, nil
	case "explain":
		return ClassRead, nil
	case "show":
		return ClassRead, nil
	case "insert", "update", "delete", "merge":
		return ClassWrite, nil
	case "create", "alter", "drop", "truncate", "grant", "revoke", "comment", "reindex", "vacuum", "cluster", "refresh":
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
		case "INSERT", "UPDATE", "DELETE", "MERGE":
			return ClassWrite, nil
		}
	}
	for _, tok := range tokens {
		if tok.punct || tok.depth != 0 {
			continue
		}
		if tok.value == "SELECT" || tok.value == "EXPLAIN" {
			if hasForUpdateOrShare(sql) {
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
		if strings.HasPrefix(s, "--") {
			nl := strings.IndexByte(s, '\n')
			if nl < 0 {
				return ""
			}
			s = strings.TrimSpace(s[nl+1:])
			continue
		}
		if strings.HasPrefix(s, "/*") {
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

// checkExplainSafe blocks EXPLAIN forms that execute the underlying statement
// (e.g. EXPLAIN ANALYZE). It also classifies the explained statement and rejects
// non-read targets so EXPLAIN ANALYZE INSERT/DDL cannot bypass policy.
func checkExplainSafe(profile, sql string) error {
	s := strings.TrimSpace(stripLeadingComments(sql))
	kw, err := leadingKeyword(s)
	if err != nil || kw != "explain" {
		return nil
	}
	upper := strings.ToUpper(s)
	if containsKeyword(upper, "ANALYZE") || containsKeyword(upper, "ANALYSE") {
		return apperrors.New(apperrors.KindPolicy, profile, "EXPLAIN ANALYZE is not allowed; it executes the statement")
	}
	inner, ok := explainedStatement(s)
	if !ok {
		return apperrors.New(apperrors.KindPolicy, profile, "could not determine EXPLAIN target statement")
	}
	innerClass, err := ClassifySQL(inner)
	if err != nil {
		return apperrors.New(apperrors.KindPolicy, profile, "could not classify EXPLAIN target: "+err.Error())
	}
	if innerClass != ClassRead {
		return apperrors.New(apperrors.KindPolicy, profile, fmt.Sprintf("EXPLAIN target is %s; only read statements may be explained", innerClass))
	}
	return nil
}

func explainedStatement(sql string) (string, bool) {
	s := strings.TrimSpace(stripLeadingComments(sql))
	if len(s) < 7 {
		return "", false
	}
	rest := strings.TrimSpace(s[7:])
	if rest == "" {
		return "", false
	}
	if strings.HasPrefix(rest, "(") {
		return statementAfterParens(rest)
	}
	return statementAfterOptions(rest)
}

func statementAfterParens(rest string) (string, bool) {
	depth := 0
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				inner := strings.TrimSpace(rest[i+1:])
				if inner == "" {
					return "", false
				}
				return inner, true
			}
		}
	}
	return "", false
}

func statementAfterOptions(rest string) (string, bool) {
	tokens := strings.Fields(rest)
	for i := 0; i < len(tokens); {
		tok := strings.ToUpper(strings.Trim(tokens[i], ","))
		switch tok {
		case "VERBOSE", "COSTS", "SETTINGS", "GENERIC_PLAN", "BUFFERS", "SERIALIZE", "WAL", "TIMING", "SUMMARY", "MEMORY":
			i++
			if i < len(tokens) && isExplainOptionValue(strings.ToUpper(tokens[i])) {
				i++
			}
		case "FORMAT":
			i++
			if i < len(tokens) {
				i++
			}
		case "ANALYZE", "ANALYSE":
			return "", false
		default:
			inner := strings.TrimSpace(strings.Join(tokens[i:], " "))
			if inner == "" {
				return "", false
			}
			return inner, true
		}
	}
	return "", false
}

func isExplainOptionValue(tok string) bool {
	switch tok {
	case "ON", "OFF", "TRUE", "FALSE", "1", "0", "TEXT", "XML", "JSON", "YAML", "NONE":
		return true
	}
	return false
}

func hasForUpdateOrShare(sql string) bool {
	var b strings.Builder
	for _, field := range strings.Fields(strings.ToUpper(stripSQLComments(sql))) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(field)
	}
	normalized := b.String()
	return containsKeyword(normalized, "FOR UPDATE") || containsKeyword(normalized, "FOR SHARE") ||
		containsKeyword(normalized, "FOR NO KEY UPDATE") || containsKeyword(normalized, "FOR KEY SHARE")
}

func hasSelectInto(sql string) bool {
	for _, tok := range scanSQLTokens(sql) {
		if !tok.punct && tok.depth == 0 && tok.value == "INTO" {
			return true
		}
	}
	return false
}

func containsKeyword(upperSQL, kw string) bool {
	idx := 0
	for {
		pos := strings.Index(upperSQL[idx:], kw)
		if pos < 0 {
			return false
		}
		pos += idx
		beforeOK := pos == 0 || !isIdentChar(upperSQL[pos-1])
		afterIdx := pos + len(kw)
		afterOK := afterIdx >= len(upperSQL) || !isIdentChar(upperSQL[afterIdx]) || kw[len(kw)-1] == ' '
		if beforeOK && afterOK {
			return true
		}
		idx = pos + 1
	}
}

func isIdentChar(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

type sqlToken struct {
	value string
	depth int
	punct bool
}

// scanSQLTokens tokenizes SQL while skipping comments, string literals,
// quoted identifiers, and dollar-quoted bodies. It is intentionally small: it
// only needs to separate keywords/parentheses reliably for policy checks.
func scanSQLTokens(sql string) []sqlToken {
	var out []sqlToken
	depth := 0
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case isSpaceByte(c):
			i++
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			i = skipBlockComment(sql, i)
		case c == '\'':
			_, i = skipSingleQuoted(sql, i)
		case c == '"':
			_, i = skipDoubleQuoted(sql, i)
		case c == '$':
			if end, ok := skipDollarQuoted(sql, i); ok {
				i = end
			} else {
				j := i + 1
				for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
					j++
				}
				i = j
			}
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

func isWordStart(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
}

func isWordChar(c byte) bool {
	return isWordStart(c) || (c >= '0' && c <= '9') || c == '$'
}

func skipBlockComment(sql string, start int) int {
	depth := 1
	i := start + 2
	for i < len(sql) && depth > 0 {
		if i+1 < len(sql) && sql[i] == '/' && sql[i+1] == '*' {
			depth++
			i += 2
			continue
		}
		if i+1 < len(sql) && sql[i] == '*' && sql[i+1] == '/' {
			depth--
			i += 2
			continue
		}
		i++
	}
	return i
}

func skipSingleQuoted(sql string, start int) (inner string, end int) {
	escapes := start > 0 && (sql[start-1] == 'e' || sql[start-1] == 'E') &&
		(start == 1 || !isWordChar(sql[start-2]))
	i := start + 1
	contentStart := i
	for i < len(sql) {
		if escapes && sql[i] == '\\' && i+1 < len(sql) {
			i += 2
			continue
		}
		if sql[i] == '\'' {
			if i+1 < len(sql) && sql[i+1] == '\'' {
				i += 2
				continue
			}
			return sql[contentStart:i], i + 1
		}
		i++
	}
	return sql[contentStart:], len(sql)
}

func skipDoubleQuoted(sql string, start int) (string, int) {
	i := start + 1
	contentStart := i
	for i < len(sql) {
		if sql[i] == '"' {
			if i+1 < len(sql) && sql[i+1] == '"' {
				i += 2
				continue
			}
			return sql[contentStart:i], i + 1
		}
		i++
	}
	return sql[contentStart:], len(sql)
}

func skipDollarQuoted(sql string, start int) (int, bool) {
	i := start + 1
	for i < len(sql) && (isWordStart(sql[i]) || (sql[i] >= '0' && sql[i] <= '9')) {
		i++
	}
	if i >= len(sql) || sql[i] != '$' {
		return 0, false
	}
	tag := sql[start : i+1]
	end := strings.Index(sql[i+1:], tag)
	if end < 0 {
		return len(sql), true
	}
	return i + 1 + end + len(tag), true
}

// stripSQLComments removes -- and /* */ comments without touching string
// literals, quoted identifiers, or dollar-quoted bodies.
func stripSQLComments(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			b.WriteByte(' ')
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			i = skipBlockComment(sql, i)
			b.WriteByte(' ')
		case c == '\'':
			_, end := skipSingleQuoted(sql, i)
			b.WriteString(sql[i:end])
			i = end
		case c == '"':
			_, end := skipDoubleQuoted(sql, i)
			b.WriteString(sql[i:end])
			i = end
		case c == '$':
			if end, ok := skipDollarQuoted(sql, i); ok {
				b.WriteString(sql[i:end])
				i = end
			} else {
				b.WriteByte(c)
				i++
			}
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
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			i = skipBlockComment(sql, i)
		case c == '\'':
			_, i = skipSingleQuoted(sql, i)
		case c == '"':
			_, i = skipDoubleQuoted(sql, i)
		case c == '$':
			if end, ok := skipDollarQuoted(sql, i); ok {
				i = end
			} else {
				i++
			}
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
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			i = skipBlockComment(sql, i)
		default:
			return true
		}
	}
	return false
}
