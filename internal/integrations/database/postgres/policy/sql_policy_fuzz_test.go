package policy

import "testing"

func FuzzClassifySQL(f *testing.F) {
	seeds := []string{
		"",
		"SELECT 1",
		"SELECT 'FOR UPDATE'",
		"SELECT * FROM users FOR\nUPDATE",
		"SELECT * INTO backup FROM users",
		"WITH x AS (SELECT 1)\nDELETE FROM t",
		"WITH x AS (INSERT INTO t VALUES (1) RETURNING *) SELECT * FROM x",
		"EXPLAIN (FORMAT JSON) SELECT 1",
		"EXPLAIN ANALYZE SELECT 1",
		"SELECT $$semi;colon$$", // dollar-quoted body
		"SELECT /* unterminated",
		"SELECT 'unterminated",
		`SELECT "quoted; identifier" FROM t`,
		"SELECT 1; DROP TABLE users",
		"SELECT $tag$body$tag$, $1 FROM t",
		"INSERT INTO t VALUES (1)",
		"CREATE TABLE t (id int)",
		"UPDATE t SET x = 1",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		if len(sql) > 64<<10 {
			t.Skip()
		}
		class, err := ClassifySQL(sql)
		if err != nil {
			return
		}
		switch class {
		case ClassRead, ClassWrite, ClassDDL:
		default:
			t.Fatalf("ClassifySQL(%q) returned unexpected class %q", sql, class)
		}
		again, err := ClassifySQL(sql)
		if err != nil || again != class {
			t.Fatalf("ClassifySQL(%q) is not deterministic: first=%q second=%q err=%v", sql, class, again, err)
		}
	})
}

func BenchmarkClassifySQL(b *testing.B) {
	cases := []struct {
		name string
		sql  string
	}{
		{"read", "SELECT id, name FROM users WHERE id = 42"},
		{"join", "SELECT u.id, count(*) FROM users u JOIN orders o ON o.user_id = u.id GROUP BY u.id"},
		{"cte_read", "WITH recent AS (SELECT * FROM orders WHERE created_at > now() - interval '1 day') SELECT count(*) FROM recent"},
		{"cte_write", "WITH recent AS (SELECT id FROM orders) DELETE FROM orders WHERE id IN (SELECT id FROM recent)"},
		{"quoted", "SELECT 'FOR UPDATE' AS marker, $$; DROP TABLE x;$$ AS literal"},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				_, _ = ClassifySQL(tc.sql)
			}
		})
	}
}

func BenchmarkCheckReadAllowed(b *testing.B) {
	sql := "EXPLAIN (FORMAT JSON) SELECT u.id, o.total FROM users u JOIN orders o ON o.user_id = u.id WHERE o.total > 10"
	for b.Loop() {
		_ = CheckReadAllowed("bench", false, sql)
	}
}
