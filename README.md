<p align="center">
  <img src="querion-logo.png" width="140" alt="Querion logo" />
</p>

Querion is a local MCP server and web dashboard that connects AI agents to **PostgreSQL, MySQL, ClickHouse, and OpenSearch** through one endpoint. It ships as a single binary with a CLI, TUI, HTTP daemon, embedded web dashboard, and stdio bridge. Connections are **read-only by default**; writes are opt-in per connection and DDL is always blocked.

## Use Cases

- Explore schemas, inspect tables, and run read-only SQL from Cursor or any MCP client.
- Debug production issues with connection-level write guards, row caps, and query timeouts.
- Manage database connections, AWS profiles, and activity history from a local web dashboard.
- Use AWS Secrets Manager, RDS IAM auth, SSM tunnels, and shared AWS profiles without hard-coding credentials.
- Keep connections in PostgreSQL when running in containers or sharing one store across daemons.

## Supported Integrations

| Integration | Highlights |
|---|---|
| **PostgreSQL** | Schema discovery, `SELECT`/`EXPLAIN`, opt-in DML, AWS Secrets Manager, RDS IAM auth, SSM tunnels, TLS/mTLS |
| **MySQL** | Schema discovery via `information_schema`, read/write SQL policy, TLS/mTLS, SSM-tunnel TLS support |
| **ClickHouse** | Native protocol driver, schema discovery, read-only/read-write SQL policy, TLS/mTLS |
| **OpenSearch** | Query DSL, documents, indices, mappings, aliases, templates, pipelines, snapshots, cluster and security operations |
| **AWS** | Named shared profiles, Secrets Manager, RDS IAM auth, SSM port forwarding |

All database integrations enforce **read-only by default**, block DDL and multi-statement SQL, classify queries before execution, and redact secrets from APIs, logs, and store snapshots.

## MCP Tools

SQL and schema tools:
- **`list_profiles`** — list connections (never returns secrets)
- **`list_schemas`** — list schemas/databases
- **`list_tables`** — list tables in a schema
- **`describe_table`** — inspect columns, types, nullability, and primary keys
- **`execute_read_query`** — run a single `SELECT`, `SHOW`, `DESCRIBE`, or safe `EXPLAIN`
- **`execute_write_query`** — run `INSERT`/`UPDATE`/`DELETE`/`REPLACE` when `allow_writes=true`

When at least one OpenSearch connection exists, Querion also registers `opensearch_*` tools for search, documents, indices, mappings, aliases, templates, pipelines, snapshots, cluster health, security, and generic operations. Mutations follow the same `allow_writes` policy.

## Web Dashboard

Querion includes an embedded React dashboard — no separate frontend server is required.

```bash
querion ui
```

Open the printed login URL (or `http://127.0.0.1:8080` when auth is disabled). The dashboard provides:
- **Connections** — search, filter, test, edit, clone, and remove connections.
- **AWS Profiles** — add or edit named AWS profiles in `~/.aws/credentials` and `~/.aws/config`, including pasted credentials blocks.
- **OpenSearch workspace** — query, browse documents/indices, and manage cluster operations.
- **Activity & Query History** — inspect requests, query executions, fingerprints, timing, and denied operations.
- **Settings** — retention, query text capture, and runtime status.

Personal edition can protect the dashboard with a local password:

```bash
export QUERION_PERSONAL_AUTH=password
querion ui
querion auth setup --username admin --password 'change-me'
```

## Quick Start

### Install with Go

```bash
go install github.com/ghrushneshr25/querion/cmd/querion@latest
```

The Go module path is `github.com/ghrushneshr25/querion`.

Start Querion:

```bash
querion        # starts the daemon and opens the TUI (asks for a first connection on a fresh machine)
querion ui     # starts the daemon with the web dashboard on 127.0.0.1:8080
```

Add a connection from the CLI:

```bash
querion connections add \
  --name local \
  --host 127.0.0.1 --port 5432 --database app --user dev \
  --password-env PGPASSWORD --sslmode disable

querion connections test local
```

Use `--engine mysql`, `--engine clickhouse`, or `--engine opensearch` for other integrations.

### Docker

```bash
docker run -d --name querion \
  -p 8080:8080 \
  -v querion-data:/home/querion/.querion \
  -v querion-aws:/home/querion/.aws \
  ghrushneshr25/querion:latest
```

Open **http://localhost:8080**. Keep the port mapping as `8080:8080`; the daemon validates the request host and port.

### Docker Compose

Run Querion with its own PostgreSQL store (recommended for containers):

```bash
docker compose up --build -d
docker compose logs -f querion
```

Or use the SQLite-only stack:

```bash
docker compose -f docker-compose.sqlite.yml up --build -d
```

Both Compose files mount `querion-data` at `/home/querion/.querion` and `querion-aws` at `/home/querion/.aws`.

### Connect an MCP Client

The simplest setup is the stdio bridge. Add this to Cursor or another MCP client:

```json
{
  "mcpServers": {
    "querion": {
      "command": "querion",
      "args": ["connect"]
    }
  }
}
```

For a standalone MCP server without the bridge:

```bash
querion serve --stdio
```

For direct HTTP MCP, use `querion endpoint --json` to get the URL and authenticate with the Personal MCP token from `~/.querion/tokens.json` (`mcp` field):

```json
{
  "url": "http://127.0.0.1:8080/mcp",
  "headers": {
    "Authorization": "Bearer <mcp-token>"
  }
}
```

## CLI and TUI

```bash
querion                         # daemon + TUI
querion ui                      # daemon + web dashboard
querion serve --http            # control/MCP HTTP daemon
querion serve --ui              # HTTP daemon with dashboard
querion serve --stdio           # standalone stdio MCP server
querion connect                 # stdio bridge to a running daemon
querion status                  # daemon/store/version status
querion endpoint                # print MCP endpoint
querion connections list        # list connections without secrets
querion connections test <name> # test a connection
querion store encrypt           # enable store encryption
querion stop                    # stop the daemon
```

The full-screen TUI supports adding, editing, testing, removing, filtering, and refreshing connections. Saving applies changes to the running daemon immediately; conflicts keep your draft and show a field-level diff with secrets redacted.

## Connections and Storage

On first start, Personal edition stores connections in the local SQLite database at `~/.querion/connections.db` (`0600`). Set `QUERION_PERSONAL_STORE_URL` to use PostgreSQL instead:

```bash
export QUERION_PERSONAL_STORE_URL='postgres://querion:secret@db.example.com:5432/querion?sslmode=require'
querion serve --ui --host 127.0.0.1 --port 8080
```

PostgreSQL tables (`personal_store_meta`, `personal_store_profiles`) are created automatically. Activity uses the shared `requests`, `query_executions`, and `audit_events` tables (SQLite fallback: `~/.querion/activity.db`).

Connection profiles support:
- **Read-only/read-write policy**: `allow_writes` defaults to `false`.
- **Row limits**: `max_rows` caps results (default `1000`); responses also stop at the 12 MiB result budget.
- **Credentials**: inline `${ENV}` references or `~/.aws` profiles with Secrets Manager/IAM/SSM.
- **AWS profiles**: edit `~/.aws/credentials` and `~/.aws/config` from the dashboard, or mount them into the container.
- **TLS**: `verify-full` (default), `verify-ca`, `require`, `prefer`, `allow`, `disable`; client cert/key for mTLS; `sslrootcert=aws-rds` uses the embedded AWS RDS CA bundle.
- **Keepalive**: active sessions and SSM tunnels reconnect automatically; changes to AWS profile files are picked up while running.

### Store Encryption

```bash
querion store encrypt
querion store rekey
querion store decrypt
```

Encryption uses AES-256-GCM envelopes and keys stored at `~/.querion/keys/store-<key_id>` (`0600`; override with `QUERION_KEY_DIR`). Back up the key directory if you need to restore an encrypted store.

## Configuration

| Variable | Default | Description |
|---|---|---|
| `QUERION_PERSONAL_STORE_URL` | empty (SQLite) | PostgreSQL URL for the Personal connection and activity store |
| `QUERION_PERSONAL_AUTH` | `none` | Dashboard auth mode: `none` or `password` |
| `QUERION_PERSONAL_AUTH_FILE` | `~/.querion/personal-auth.json` | Dashboard password credentials file |
| `QUERION_KEY_DIR` | `~/.querion/keys` | Optional store encryption key directory |
| `QUERION_TOKEN_FILE` | `~/.querion/tokens.json` | Personal daemon/MCP token file |
| `QUERION_SSM_READY_TIMEOUT` | `60s` | SSM tunnel startup wait timeout |

## Security Notes

- **Read-only by default.** `allow_writes` is opt-in per connection; DDL is always blocked.
- Use a least-privilege database account in addition to Querion's query policy.
- Keep dashboard login URLs private. The URL contains a single-use token exchanged for an `HttpOnly`, same-origin session cookie.
- Prefer environment references or AWS secret resolvers over inline passwords. Inline secrets are redacted from state APIs and can be encrypted at rest.
- Do not expose port `8080` publicly unless you enable dashboard password auth or place the daemon behind an authenticated proxy.
- MCP responses can contain query results; treat local and development databases accordingly.

## Development

Requirements: Go 1.27+. Node.js 20.19+ and npm are only needed to rebuild the embedded dashboard; committed `internal/ui/dist` assets are used by normal Go builds and tests.

```bash
go test ./...
cd frontend && npm ci && npm run build && cd ..
make build
```

Frontend development uses two terminals:

```bash
# Terminal 1: backend
querion serve --ui --host 127.0.0.1 --port 8080

# Terminal 2: Vite dev server with HMR
cd frontend && npm ci && npm run dev
```

Vite listens on `http://127.0.0.1:5173` and proxies `/api` and `/login` to port `8080`.

See [`internal/integrations/README.md`](internal/integrations/README.md) and [`internal/common/README.md`](internal/common/README.md) for integration architecture and extension guidance.
