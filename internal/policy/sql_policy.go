package policy

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/ghrushneshr25/querion/internal/apperrors"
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
		if hasForUpdateOrShare(strings.ToUpper(trimmed)) {
			return ClassWrite, nil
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
	upper := strings.ToUpper(sql)
	for _, kw := range []string{"INSERT ", "UPDATE ", "DELETE ", "MERGE "} {
		if containsKeyword(upper, kw) {
			return ClassWrite, nil
		}
	}
	if containsKeyword(upper, "SELECT ") || containsKeyword(upper, "EXPLAIN ") {
		if hasForUpdateOrShare(upper) {
			return ClassWrite, nil
		}
		return ClassRead, nil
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

func hasForUpdateOrShare(upper string) bool {
	return containsKeyword(upper, "FOR UPDATE") || containsKeyword(upper, "FOR SHARE") ||
		containsKeyword(upper, "FOR NO KEY UPDATE") || containsKeyword(upper, "FOR KEY SHARE")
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

func hasMultiStatement(sql string) bool {
	inSingle := false
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		if c == '\'' {
			if inSingle && i+1 < len(sql) && sql[i+1] == '\'' {
				i++
				continue
			}
			inSingle = !inSingle
			continue
		}
		if c == ';' && !inSingle {
			rest := strings.TrimSpace(sql[i+1:])
			if rest != "" {
				return true
			}
		}
	}
	return false
}
