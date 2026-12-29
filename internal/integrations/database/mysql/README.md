# MySQL integration

MySQL is supported as a SQL database engine alongside PostgreSQL, ClickHouse, and OpenSearch.

## Connection profile

```json
{
  "name": "orders",
  "connection": {
    "engine": "mysql",
    "host": "127.0.0.1",
    "port": 3306,
    "database": "app",
    "user": "app_ro",
    "sslmode": "verify-full"
  },
  "credentials": {
    "provider": "inline",
    "password": "${MYSQL_PASSWORD}"
  },
  "allow_writes": false,
  "max_rows": 1000
}
```

- Default protocol port: `3306`.
- SSL modes: `verify-full` (default), `verify-ca`, `require`, `prefer`, `allow`, `disable`. Use `disable` for plaintext local MySQL.
- Passwords use the existing inline credential provider and support `${ENV}` references.

## CLI

```bash
querion connections add \
  --engine mysql \
  --name orders \
  --host 127.0.0.1 \
  --port 3306 \
  --database app \
  --user app_ro \
  --password-env MYSQL_PASSWORD \
  --sslmode disable

querion connections test orders
querion connections edit orders --allow-writes
```

## Behavior

- Read-only by default (`allow_writes=false`); mutations are rejected before provider I/O.
- Read path allows a single `SELECT`, `TABLE`, `VALUES`, `WITH ... SELECT`, `SHOW`, `DESCRIBE`/`DESC`, or safe `EXPLAIN`.
- Write path allows `INSERT`, `UPDATE`, `DELETE`, `REPLACE`, and `LOAD DATA` only when `allow_writes=true`.
- DDL, administrative statements, and stored procedure calls (`CREATE`, `ALTER`, `DROP`, `TRUNCATE`, `RENAME`, `GRANT`, `SET`, `CALL`, etc.) are always blocked.
- Multi-statement SQL, executable `/*! ... */` comments, `EXPLAIN ANALYZE`, `SELECT ... INTO`, `FOR UPDATE`/`FOR SHARE`, and `LOCK IN SHARE MODE` are blocked.
- Schema discovery uses `information_schema.schemata`, `information_schema.tables`, and `information_schema.columns`.
- TLS supports system roots, custom CA PEM bundles (including the embedded AWS RDS bundle), client certificates, and hostname verification.
