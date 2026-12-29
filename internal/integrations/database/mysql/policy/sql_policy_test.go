package policy

import (
	"strings"
	"testing"
)

func TestClassifyMySQLReadWriteDDL(t *testing.T) {
	reads := []string{
		"SELECT 1",
		"  /* lead */ SELECT * FROM events WHERE name = '-- not comment'",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"SHOW DATABASES",
		"SHOW TABLES FROM analytics",
		"DESCRIBE analytics.events",
		"DESC analytics.events",
		"EXPLAIN SELECT * FROM events",
		"EXPLAIN FORMAT=JSON SELECT * FROM events",
		"EXPLAIN FOR CONNECTION 12",
		"TABLE events",
		"VALUES ROW(1, 2)",
		"SELECT `update`, `delete` FROM events # trailing comment",
		"SELECT 1 -- comment\n",
	}
	for _, sql := range reads {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassRead {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want read", sql, class, err)
		}
		if err := CheckReadAllowed("my", false, sql); err != nil {
			t.Fatalf("CheckReadAllowed(%q): %v", sql, err)
		}
	}
	writes := []string{
		"INSERT INTO events VALUES (1)",
		"INSERT INTO events SELECT * FROM staging",
		"UPDATE events SET name = 'x'",
		"DELETE FROM events WHERE id = 1",
		"REPLACE INTO events VALUES (1, 'x')",
		"LOAD DATA INFILE '/tmp/events.csv' INTO TABLE events",
		"WITH x AS (SELECT 1) INSERT INTO events SELECT * FROM x",
	}
	for _, sql := range writes {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassWrite {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want write", sql, class, err)
		}
		if err := CheckWriteAllowed("my", false, sql); err == nil {
			t.Fatalf("read-only CheckWriteAllowed(%q) allowed", sql)
		}
		if err := CheckWriteAllowed("my", true, sql); err != nil {
			t.Fatalf("writable CheckWriteAllowed(%q): %v", sql, err)
		}
	}
	ddls := []string{
		"CREATE TABLE events (id BIGINT PRIMARY KEY)",
		"ALTER TABLE events ADD COLUMN name TEXT",
		"DROP TABLE events",
		"TRUNCATE TABLE events",
		"RENAME TABLE a TO b",
		"GRANT SELECT ON *.* TO reader",
		"REVOKE SELECT ON *.* FROM reader",
		"OPTIMIZE TABLE events",
		"ANALYZE TABLE events",
		"FLUSH TABLES",
		"CALL cleanup_events()",
		"SET GLOBAL max_connections = 100",
		"LOCK TABLES events WRITE",
	}
	for _, sql := range ddls {
		class, err := ClassifySQL(sql)
		if err != nil || class != ClassDDL {
			t.Fatalf("ClassifySQL(%q) = %q, %v; want ddl", sql, class, err)
		}
		if err := CheckReadAllowed("my", true, sql); err == nil {
			t.Fatalf("read tool allowed DDL %q", sql)
		}
		if err := CheckWriteAllowed("my", true, sql); err == nil {
			t.Fatalf("write tool allowed DDL %q", sql)
		}
	}
}

func TestMySQLMultiStatementCommentAndExplainSafety(t *testing.T) {
	if _, err := ClassifySQL("SELECT 1; SELECT 2"); err == nil {
		t.Fatal("multi-statement SQL must be rejected")
	}
	if _, err := ClassifySQL("SELECT ';' AS semicolon;"); err != nil {
		t.Fatalf("single statement with semicolon in string should be allowed: %v", err)
	}
	if _, err := ClassifySQL("SELECT 1; -- trailing comment"); err != nil {
		t.Fatalf("trailing semicolon/comment should be allowed: %v", err)
	}
	if _, err := ClassifySQL("SELECT 1; # trailing comment"); err != nil {
		t.Fatalf("trailing semicolon/hash comment should be allowed: %v", err)
	}
	if _, err := ClassifySQL("SELECT 1 /*!50000 UNION SELECT 2 */"); err == nil {
		t.Fatal("executable comments must be rejected")
	}
	if err := CheckReadAllowed("my", false, "EXPLAIN ANALYZE SELECT 1"); err == nil {
		t.Fatal("EXPLAIN ANALYZE must be blocked")
	}
	if err := CheckReadAllowed("my", false, "EXPLAIN ANALYZE INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("EXPLAIN ANALYZE INSERT must be blocked")
	}
	if err := CheckReadAllowed("my", false, "EXPLAIN INSERT INTO events VALUES (1)"); err == nil {
		t.Fatal("EXPLAIN of INSERT must be blocked")
	}
	if err := CheckReadAllowed("my", false, "SELECT * INTO OUTFILE '/tmp/out.csv' FROM events"); err == nil {
		t.Fatal("SELECT INTO OUTFILE must be blocked")
	}
	if err := CheckReadAllowed("my", false, "SELECT * FROM events FOR UPDATE"); err == nil {
		t.Fatal("FOR UPDATE must be blocked on read path")
	}
	if err := CheckReadAllowed("my", false, "SELECT * FROM events LOCK IN SHARE MODE"); err == nil {
		t.Fatal("LOCK IN SHARE MODE must be blocked on read path")
	}
	// A leading -- without required whitespace is not a MySQL comment.
	if _, err := ClassifySQL("--+DELETE FROM events"); err == nil {
		t.Fatalf("expected invalid SQL, got nil error")
	}
	err := CheckReadAllowed("my", false, "not valid sql")
	if err == nil || !strings.Contains(err.Error(), "unsupported statement type") {
		t.Fatalf("unknown statement error = %v", err)
	}
}
