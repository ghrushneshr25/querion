package policy

import (
	"testing"

	"github.com/ghrushneshr25/querion/internal/apperrors"
)

func TestClassifyReadWriteDDL(t *testing.T) {
	tests := []struct {
		sql   string
		class Class
	}{
		{"SELECT 1", ClassRead},
		{"EXPLAIN SELECT 1", ClassRead},
		{"INSERT INTO t VALUES (1)", ClassWrite},
		{"UPDATE t SET x = 1", ClassWrite},
		{"DELETE FROM t", ClassWrite},
		{"DROP TABLE t", ClassDDL},
	}
	for _, tc := range tests {
		class, err := ClassifySQL(tc.sql)
		if err != nil {
			t.Fatalf("%q: %v", tc.sql, err)
		}
		if class != tc.class {
			t.Fatalf("%q: got %q want %q", tc.sql, class, tc.class)
		}
	}
}

func TestMultiStatementRejected(t *testing.T) {
	_, err := ClassifySQL("SELECT 1; SELECT 2")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestReadOnlyBlocksDelete(t *testing.T) {
	err := CheckWriteAllowed("p", false, "DELETE FROM users WHERE id = 1")
	if err == nil {
		t.Fatal("expected policy error")
	}
	app, ok := err.(*apperrors.Error)
	if !ok || app.Kind != apperrors.KindPolicy {
		t.Fatalf("got %#v", err)
	}
}

func TestDDLAlwaysBlocked(t *testing.T) {
	err := CheckWriteAllowed("p", true, "DROP TABLE users")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestReadToolBlocksInsert(t *testing.T) {
	err := CheckReadAllowed("p", true, "INSERT INTO t VALUES (1)")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestReadToolBlocksExplainAnalyze(t *testing.T) {
	cases := []string{
		"EXPLAIN ANALYZE DELETE FROM users WHERE id = 1",
		"EXPLAIN ANALYZE INSERT INTO t VALUES (1)",
		"EXPLAIN (ANALYZE TRUE) SELECT * FROM users",
		"EXPLAIN (ANALYZE, BUFFERS) DROP TABLE users",
		"explain analyze select 1",
	}
	for _, sql := range cases {
		if err := CheckReadAllowed("p", false, sql); err == nil {
			t.Fatalf("expected error for %q", sql)
		}
	}
}

func TestReadToolBlocksExplainOfWrite(t *testing.T) {
	err := CheckReadAllowed("p", false, "EXPLAIN DELETE FROM users")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestReadToolRejectsUnidentifiableExplain(t *testing.T) {
	for _, sql := range []string{"EXPLAIN", "EXPLAIN (FORMAT JSON)"} {
		if err := CheckReadAllowed("p", false, sql); err == nil {
			t.Fatalf("expected error for %q", sql)
		}
	}
}

func TestClassifyTreatsQuotedForUpdateAsWrite(t *testing.T) {
	class, err := ClassifySQL("SELECT 'FOR UPDATE'")
	if err != nil {
		t.Fatal(err)
	}
	if class != ClassWrite {
		t.Fatalf("got %q want %q", class, ClassWrite)
	}
}

func TestReadToolAllowsExplainSelect(t *testing.T) {
	cases := []string{
		"EXPLAIN SELECT 1",
		"EXPLAIN (FORMAT JSON) SELECT * FROM users",
		"EXPLAIN SELECT * FROM users WHERE id = 1",
	}
	for _, sql := range cases {
		if err := CheckReadAllowed("p", false, sql); err != nil {
			t.Fatalf("unexpected error for %q: %v", sql, err)
		}
	}
}

func TestReadToolBlocksSelectForUpdate(t *testing.T) {
	err := CheckReadAllowed("p", false, "SELECT * FROM users FOR UPDATE")
	if err == nil {
		t.Fatal("expected error")
	}
}
