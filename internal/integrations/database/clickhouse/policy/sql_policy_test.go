package policy

import (
	"strings"
	"testing"
)

func TestClassifyClickHouseReadWriteDDL(t *testing.T) {
	reads := []string{
		"SELECT 1",
		"  /* lead */ SELECT * FROM events WHERE name = '-- not comment'",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SHOW DATABASES",
		"SHOW TABLES FROM analytics",
		"DESCRIBE TABLE analytics.events",
		"DESC analytics.events",
		"EXPLAIN SELECT * FROM events",
		"EXPLAIN PLAN SELECT * FROM events",
		"EXPLAIN SYNTAX SELECT * FROM events",
	}
	for _, sql := range reads {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassRead {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want read", sql, class, err)
		}
		if err := CheckReadAllowed("ch", false, sql); err != nil {
			t.Fatalf("CheckReadAllowed(%q): %v", sql, err)
		}
	}
	writes := []string{
		"INSERT INTO events VALUES (1)",
		"INSERT INTO events SELECT * FROM staging",
		"UPDATE events SET name = 'x'",
		"DELETE FROM events WHERE id = 1",
		"WITH x AS (SELECT 1) INSERT INTO events SELECT * FROM x",
	}
	for _, sql := range writes {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassWrite {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want write", sql, class, err)
		}
		if err := CheckWriteAllowed("ch", false, sql); err == nil {
			t.Fatalf("read-only CheckWriteAllowed(%q) allowed", sql)
		}
		if err := CheckWriteAllowed("ch", true, sql); err != nil {
			t.Fatalf("writable CheckWriteAllowed(%q): %v", sql, err)
		}
	}
	ddls := []string{
		"CREATE TABLE events (id UInt64) ENGINE = MergeTree ORDER BY id",
		"ALTER TABLE events DELETE WHERE id = 1",
		"DROP TABLE events",
		"TRUNCATE TABLE events",
		"OPTIMIZE TABLE events",
		"SYSTEM RELOAD DICTIONARIES",
		"RENAME TABLE a TO b",
		"GRANT SELECT ON *.* TO reader",
	}
	for _, sql := range ddls {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassDDL {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want ddl", sql, class, err)
		}
		if err := CheckReadAllowed("ch", true, sql); err == nil {
			t.Fatalf("read tool allowed DDL %q", sql)
		}
		if err := CheckWriteAllowed("ch", true, sql); err == nil {
			t.Fatalf("write tool allowed DDL %q", sql)
		}
	}
}

func TestClickHouseMultiStatementAndExplainSafety(t *testing.T) {
	if _, err := ClassifySQL("SELECT 1; SELECT 2"); err == nil {
		t.Fatal("multi-statement SQL must be rejected")
	}
	if _, err := ClassifySQL("SELECT ';' AS semicolon;"); err != nil {
		t.Fatalf("single statement with semicolon in string should be allowed: %v", err)
	}
	if _, err := ClassifySQL("SELECT 1; -- trailing comment"); err != nil {
		t.Fatalf("trailing semicolon/comment should be allowed: %v", err)
	}
	if err := CheckReadAllowed("ch", false, "EXPLAIN ANALYZE SELECT 1"); err == nil {
		t.Fatal("EXPLAIN ANALYZE must be blocked")
	}
	if err := CheckReadAllowed("ch", false, "EXPLAIN ANALYZE INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("EXPLAIN ANALYZE INSERT must be blocked")
	}
	if err := CheckReadAllowed("ch", false, "EXPLAIN INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("EXPLAIN of INSERT must be blocked")
	}
	if err := CheckReadAllowed("ch", false, "SELECT * INTO OUTFILE 'out.csv' FROM events"); err == nil {
		t.Fatal("SELECT INTO OUTFILE must be blocked")
	}
	if err := CheckReadAllowed("ch", false, "SELECT * FROM events FOR UPDATE"); err == nil {
		t.Fatal("FOR UPDATE must be blocked on read path")
	}
	if _, err := ClassifySQL("MERGE INTO events USING staging ON events.id = staging.id WHEN MATCHED THEN UPDATE SET name = staging.name"); err != nil {
		t.Fatal(err)
	}
	err := CheckReadAllowed("ch", false, "not valid sql")
	if err == nil || !strings.Contains(err.Error(), "unsupported statement type") {
		t.Fatalf("unknown statement error = %v", err)
	}
}
