package platform

import "testing"

func FuzzFingerprintSQL(f *testing.F) {
	seeds := []string{
		"",
		"SELECT id, name FROM users WHERE email = 'a@example.com' AND id IN (1, 2, $3)",
		"/* comment */ SELECT $$secret$$, $tag$more secret$tag$ FROM t",
		`SELECT "Users".id FROM "Users" WHERE "Users"."Name" = 'x' -- trailing`,
		"UPDATE t SET a = 1 WHERE id = 2",
		"SELECT 'unterminated",
		"SELECT /* unterminated",
		"SELECT $tag$unterminated",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		if len(sql) > 64<<10 {
			t.Skip()
		}
		first := FingerprintSQL(sql)
		second := FingerprintSQL(sql)
		if first != second {
			t.Fatalf("FingerprintSQL(%q) is not deterministic: %q != %q", sql, first, second)
		}
		_ = NormalizeSQL(sql)
	})
}

func FuzzRedactQueryText(f *testing.F) {
	seeds := []string{
		"",
		"SELECT * FROM users WHERE password = 'hunter2'",
		"SELECT 'postgres://user:pass@host/db', 'token=abcdef'",
		"INSERT INTO tokens(token) VALUES ('secret-value')",
		"SELECT $$password = 'p'$$",
		"SELECT 'unterminated",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > 64<<10 {
			t.Skip()
		}
		for _, mode := range []QueryTextMode{QueryTextFull, QueryTextRedacted, QueryTextDisabled} {
			text, applied := RedactQueryText(query, mode)
			if mode == QueryTextDisabled && (text != nil || applied) {
				t.Fatalf("disabled mode returned text=%v applied=%v for %q", text, applied, query)
			}
		}
	})
}

func BenchmarkFingerprintSQL(b *testing.B) {
	sql := `SELECT u.id, u.email, count(o.id) FROM "Users" u LEFT JOIN orders o ON o.user_id = u.id WHERE u.email = 'a@example.com' AND o.created_at > '2026-01-01' GROUP BY u.id, u.email`
	for b.Loop() {
		_ = FingerprintSQL(sql)
	}
}

func BenchmarkNormalizeSQL(b *testing.B) {
	sql := `/* load */ SELECT id, name FROM "Users" WHERE email = 'a@example.com' AND id IN (1, 2, $3) -- trailing`
	for b.Loop() {
		_ = NormalizeSQL(sql)
	}
}

func BenchmarkRedactQueryText(b *testing.B) {
	sql := `SELECT * FROM users WHERE password = 'hunter2' AND url = 'postgres://u:p@host/db' AND token = 'abcd1234'`
	for _, mode := range []QueryTextMode{QueryTextFull, QueryTextRedacted, QueryTextDisabled} {
		b.Run(string(mode), func(b *testing.B) {
			for b.Loop() {
				_, _ = RedactQueryText(sql, mode)
			}
		})
	}
}
