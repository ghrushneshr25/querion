# ClickHouse integration

ClickHouse is supported as a SQL database engine alongside PostgreSQL and OpenSearch.

## Connection profile

```json
{
  "name": "analytics",
  "connection": {
    "engine": "clickhouse",
    "host": "127.0.0.1",
    "port": 9000,
    "database": "default",
    "user": "default",
    "sslmode": "verify-full"
  },
  "credentials": {
    "provider": "inline",
    "password": "${CLICKHOUSE_PASSWORD}"
  },
  "allow_writes": false,
  "max_rows": 1000
}
```

- Default native protocol port: `9000` (`9440` for TLS).
- SSL modes: `verify-full` (default), `verify-ca`, `require`, `prefer`, `allow`, `disable`. Use `disable` for plaintext local ClickHouse.
- Passwords use the existing inline credential provider and support `${ENV}` references.

## CLI

```bash
querion connections add \
  --engine clickhouse \
  --name analytics \
  --host 127.0.0.1 \
  --port 9000 \
  --database default \
  --user default \
  --password-env CLICKHOUSE_PASSWORD \
  --sslmode disable

querion connections test analytics
querion connections edit analytics --allow-writes
```

## Behavior

- Read-only by default (`allow_writes=false`); mutations are rejected before provider I/O.
- Read path allows a single `SELECT`, `WITH ... SELECT`, `SHOW`, `DESCRIBE`/`DESC`, or safe `EXPLAIN`.
- Write path allows `INSERT`, `UPDATE`, `DELETE`, and `MERGE` only when `allow_writes=true`.
- DDL and administrative statements (`CREATE`, `ALTER`, `DROP`, `TRUNCATE`, `OPTIMIZE`, `SYSTEM`, `RENAME`, etc.) are always blocked.
- Multi-statement SQL, `EXPLAIN ANALYZE`, `SELECT INTO`, and `FOR UPDATE` are blocked.
- Schema discovery lists ClickHouse databases from `system.databases`, tables from `system.tables`, and columns from `system.columns`.
- TLS supports system roots, custom CA PEM bundles (including the embedded AWS RDS bundle), client certificates, and hostname verification.
