# querion

Querion is a local PostgreSQL connection manager and [Model Context Protocol](https://modelcontextprotocol.io/) server for Cursor and other MCP hosts. It ships one binary with a TUI, a long-lived loopback HTTP daemon, and a stdio bridge. Agents explore schema and run `SELECT`/`EXPLAIN` by default, with opt-in DML per connection.

## Requirements

- Go 1.25+ to build
- Node.js 20.19+ and npm are required only when developing or rebuilding the embedded web dashboard; released Go builds and tests use the committed `internal/ui/dist` assets and do not need Node.js at runtime
- PostgreSQL reachable from your machine
- Local `0600` files under `~/.querion` for Personal daemon tokens, optional store encryption keys, and Personal password credentials (created on demand; no OS keychain is used)
- For AWS-backed profiles: [AWS CLI v2](https://docs.aws.amazon.com/cli/), [Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html), and named profiles in `~/.aws/credentials` / `~/.aws/config`

## Install

```bash
go install github.com/ghrushneshr25/querion/cmd/querion@latest
```

Or from a clone, including the embedded React dashboard:

```bash
make build
```

`make build` installs the frontend dependencies, builds the Vite production bundle into `internal/ui/dist`, and compiles the self-contained Go binary at `bin/querion`. To run the steps manually:

```bash
cd frontend
npm ci
npm run build
cd ..
go build -o bin/querion ./cmd/querion
```

The generated files under `internal/ui/dist` are committed so plain `go build` and `go test ./...` work without installing Node.js. Re-run the frontend build after changing anything in `frontend/`.

The documented install path assumes the repository is `ghrushneshr25/querion`.

## First run

```bash
querion
```

This ensures one detached daemon is running, then opens the TUI. On a fresh machine the TUI asks for the first connection. Saving a connection applies it immediately; there is no separate refresh step. New connections are tested before they are written; uncheck **Test before save** in the form or pass `--skip-test` to the CLI to override that validation. Closing the TUI leaves the daemon and agent sessions running.

`querion` starts the daemon with an ephemeral port and records it in `~/.querion/server.json`. Use `querion serve --http` for a foreground daemon; it defaults to `127.0.0.1:7777`. Add `--ui` to mount the embedded web dashboard on that same HTTP listener (`querion serve --ui --port 8080`); the dashboard stays disabled unless `--ui` is passed. For a host that cannot run the bridge, `querion serve --stdio` runs the standalone stdio server against the same store. `--stdio` cannot be combined with `--http` or `--ui`.

## TUI

`querion` opens a full-screen terminal application. It uses the alternate screen buffer, a persistent header with daemon/store/encryption state, a connection list, a detail pane, and a contextual footer.

```text
 querion  v0.1.0                  ● daemon online · gen 3 · store ready · enc off
──────────────────────────────────────────────────────────────────────────────
╭ Connections 2 ──────────────╮ ╭ local  postgres  read-only ────────────────╮
│ ▸ local                     │ │ Host         127.0.0.1:54329               │
│   postgres · postgres       │ │ Database     postgres                      │
│   second                    │ │ User         postgres                      │
│   postgres · postgres       │ │ SSL mode     disable                       │
│                             │ │ Credentials  env reference · ${PGPASSWORD} │
╰─────────────────────────────╯ ╰────────────────────────────────────────────╯
 ↑↓ move  enter pane  a add  e edit  d delete  t test  r refresh  x encryption
 ? help  / filter  q quit
```

| Key | Action |
|-----|--------|
| `↑`/`k`, `↓`/`j` | Move selection |
| `g` / `G` | Jump to top / bottom |
| `enter` | Open detail in compact mode |
| `tab` | Switch panes |
| `/` | Filter by name, database, or host |
| `a` | Add connection |
| `e` | Edit selected connection |
| `d` | Remove selected connection |
| `t` | Test selected connection |
| `r` | Preview and apply external store changes |
| `x` | Encryption and token actions |
| `?` | Keyboard shortcuts |
| `q` / `ctrl+c` | Quit and restore the terminal |

The add/edit form is keyboard-driven: `↑↓` moves between fields, `←→` changes selects and toggles, `enter` advances, `ctrl+s` saves, and `esc` cancels. Leave **Database** blank and save: querion connects through `postgres` (falling back to `template1`), lists connectable databases, and asks you to select one before writing the profile. Press `esc` while the discovery spinner is visible to cancel a slow tunnel or network attempt. Empty and narrow terminals collapse to a single-pane layout automatically.

## Web UI

The dashboard is a React + TypeScript app built with Vite and embedded in the Go binary. It is served by the daemon's existing HTTP listener; there is no separate frontend server and no Node.js dependency at runtime.

```bash
querion ui
```

`querion ui` binds to `127.0.0.1:8080`, starts a foreground daemon with the dashboard mounted, prints the actual listening address and a one-time login URL, and opens the browser unless `--no-open` is set. Use `--host` and `--port` to change the bind address (`--port 0` picks an ephemeral port). The banner and login URL always reflect the actual bound host and port. Binding a wildcard address (`0.0.0.0` or `::`) is supported explicitly for trusted networks and prints a warning; the login URL still points at loopback.

To serve the dashboard from a foreground HTTP daemon with the existing `serve` command, add `--ui`:

```bash
querion serve --ui --host 127.0.0.1 --port 8080
```

Without `--ui`, `querion serve --http` serves only the control API and MCP endpoint; dashboard routes return `404`. Port conflicts, a failed bind, or an existing daemon fail with a clear startup error. `SIGINT`/`SIGTERM` gracefully shut down the listener, remove the daemon descriptor, and release the start lock.

The page shows connections as cards with search, transport filters, and sorting. Click a card to open its details and edit, remove, or test it. The editor preserves the legacy fields: engine/host/port/database/user, SSL mode, CA source (`system`, embedded `aws-rds`, or custom CA path), client certificate and key, inline secret with separate environment-reference input, AWS Secrets Manager and IAM settings, and AWS SSM tunnel parameters. It can add, edit, remove, test, and apply connections, uses the same store revision/fingerprint CAS rules, and auto-applies successful saves to the daemon.

The browser never receives the admin token: the printed one-time login URL is exchanged for an `HttpOnly`, `SameSite=Strict` session cookie. Dashboard `/api/*` calls are same-origin, mutating calls require the `X-Querion-UI` header and a matching origin, and the host guard validates the exact configured host and port. Responses include CSP and the other security headers. Built assets under `/assets/` are served immutable from the embed, client-side routes fall back to the React shell, and missing assets or unknown `/api/*` paths return errors instead of `index.html`.

Keyboard: `/` focuses the filter, `a` adds, `r` refreshes, `e` edits the selected connection, arrow keys move the selection, and `esc` closes the drawer.

### Frontend development

Run the Go backend and the Vite dev server in two terminals:

```bash
# Terminal 1: Go backend on the default dev target port
querion serve --ui --host 127.0.0.1 --port 8080

# Terminal 2: Vite dev server with HMR
cd frontend
npm ci
npm run dev
```

Vite listens on `http://127.0.0.1:5173` and proxies `/api` and `/login` to `http://127.0.0.1:8080` (override with `VITE_BACKEND_URL`). Open the login URL printed by the backend but use the Vite origin, for example `http://127.0.0.1:5173/login?token=<one-time-token>`, so the session cookie is issued for the dev origin. Edit files under `frontend/src`; HMR updates the browser without restarting Go. Run `npm run build` in `frontend/` to regenerate `internal/ui/dist` for embedding.

## Connections and storage

Connections live in the SQLite database `~/.querion/connections.db` inside a `0700` directory. The database file is `0600` (its WAL/SHM sidecars are kept `0600` too).

By default the store is a plaintext SQLite database so it works without a local key file dependency. **Encryption is opt-in.** Enable it from the TUI (**7) Encryption**) or with:

```bash
querion store encrypt
querion store rekey
querion store decrypt
```

When encryption is enabled, each profile payload (including its name and fingerprint) is stored as an AES-256-GCM envelope; the database keeps only the opaque profile ID, ordering, encryption metadata, and key ID in plaintext. The 32-byte key is generated locally and stored at `~/.querion/keys/store-<key_id>` (`0600`; override the directory with `QUERION_KEY_DIR`); it is never written into the connection file, descriptor, JSON output, or logs. No macOS or OS keychain is used. `store rekey` writes a new key under a new key ID and keeps the old key, so encrypted backups remain readable. Losing the local key file makes the encrypted store unrecoverable.

**Upgrading from v0.1:** v0.2 removes OS keychain integration completely. Keys and daemon tokens that v0.1 stored in the OS keychain are not imported automatically. If a v0.1 encrypted store reports a missing key, export the old key from the OS keychain yourself, store it as base64 in `~/.querion/keys/store-<key_id>` with mode `0600`, and reopen the store — or recreate the store. Personal daemon tokens regenerate in `~/.querion/tokens.json` on first start.

An existing JSON store at `~/.querion/connections.json` is imported into `connections.db` automatically on first open (and moved aside as `connections.json.bak.<timestamp>`). Both plaintext and encrypted JSON stores are migrated, preserving the encryption state and key ID.

`querion` accepts an empty connection list. A locked or corrupt store fails closed and disables writes; the TUI shows recovery instead of the create-first form.

### Store commands

| Command | Purpose |
|---------|---------|
| `querion connections list [--json]` | List connections without secrets |
| `querion connections show <name> [--json]` | Show one connection without secrets |
| `querion connections add ...` | Add a connection from flags or `--from-json -`; validates the draft and applies the saved store automatically, `--skip-test` skips validation |
| `querion connections edit <name> ...` | Edit selected fields; writes use revision + fingerprint CAS |
| `querion connections remove <name> --yes` | Remove a connection |
| `querion connections test <name>` | Test through the daemon, or locally as a non-authoritative fallback |
| `querion import <legacy-config> [--merge|--replace]` | Import an old `profiles` config |
| `querion refresh [--confirm]` | Preview/apply the store to the running daemon |
| `querion status [--json]` | Daemon version, generation, store revision, encryption state, reload error |
| `querion endpoint [--json]` | Print the MCP endpoint |
| `querion ui [--host 127.0.0.1] [--port 8080] [--no-open]` | Run the daemon with the embedded web dashboard, single listener, one-time login URL |
| `querion serve --http [--host 127.0.0.1] [--port 7777]` | Run the foreground control/MCP HTTP daemon (dashboard disabled unless `--ui`) |
| `querion serve --ui [--host 127.0.0.1] [--port 7777]` | Run the foreground HTTP daemon with the embedded web dashboard mounted |
| `querion token rotate` | Rotate both Personal daemon tokens in `~/.querion/tokens.json` (`0600`) |
| `querion stop` | Stop the daemon through the authenticated control API |

Writes never use last-write-wins. Every save carries the store revision and a per-connection fingerprint. A conflict keeps the draft, reports a field-level diff with secrets redacted, and offers merge, keep mine, take theirs, save as a copy, or cancel. The TUI implements those choices; scripted commands return the conflict.

### Connection fields

```json
{
  "name": "local_app",
  "connection": {
    "engine": "postgres",
    "host": "127.0.0.1",
    "port": 5432,
    "database": "app",
    "user": "dev",
    "sslmode": "disable"
  },
  "credentials": {
    "provider": "inline",
    "password": "${LOCAL_PG_PASSWORD}"
  },
  "allow_writes": false,
  "max_rows": 1000
}
```

On disk the store is a SQLite database with a `meta` table (schema version, encryption state, key ID) and a `profiles` table (ordered profiles keyed by an immutable `id`, with the profile JSON stored in a `payload` column). Each connection carries an immutable `id` that survives renames. Legacy JSON stores are migrated automatically; legacy config files use a `profiles` root and are handled only by `querion import`.

- `credentials.provider` is `inline` (`${ENV}` references preferred) or `aws_secrets_manager`.
- `aws` is optional: `profile`, `region`, and `ssm_tunnel` for port forwarding.
- `allow_insecure_tunnel_tls` defaults to false. A tunneled profile whose `sslmode` is not `verify-ca` or `verify-full` must set it explicitly.
- `max_rows` is a row cap. Read results also stop before a 12 MiB serialized-byte budget and set `truncated`.
- When exactly one profile is configured, tools may omit `profile`.

## Logs and error details

The CLI, TUI, and daemon append structured diagnostics to:

```text
~/.querion/querion.log       0600
```

In the TUI, errors open a full-screen pop-up automatically with the complete error. Close it with the **✕** button, `esc`, or by pressing **`!`** on the main screen to re-open the last error. The pop-up scrolls and shows the log path. Common entries include:

- connection tests and the full database/credential error
- database discovery failures
- refresh preview/apply failures
- save conflicts and validation errors
- encryption and token-rotation failures
- daemon startup and store-load failures

For live diagnostics:

```bash
tail -f ~/.querion/querion.log
```

The detached daemon’s stdout/stderr also goes to `~/.querion/server.log`.

SSM tunnel startup waits 60 seconds for the local forward to accept connections. If the `session-manager-plugin` exits early, querion reports its output immediately instead of waiting for the timeout. To extend the wait, set `QUERION_SSM_READY_TIMEOUT` (for example `90s`) in the daemon’s environment, then restart the daemon.


### TLS and certificate authentication

| Setting | When to use it |
|---------|----------------|
| `verify-full` | **Best default.** Verifies the CA **and** the certificate hostname. Through an SSM tunnel, querion uses the tunnel's remote `host` parameter as the TLS server name, not `127.0.0.1`. |
| `verify-ca` | Verifies the CA but not the hostname. Use only when the certificate hostname cannot match, such as a tunnel whose remote host is not present in the certificate. |
| `require` | Encrypts traffic but does **not** verify the server certificate. Not suitable for production. |
| `allow` / `prefer` | Opportunistic encryption; do not use for certificate authentication. |
| `disable` | No TLS. Local development only. |

`sslmode` defaults to `verify-full`, so a connection verifies both the certificate chain and the hostname unless you explicitly override it. For AWS RDS and Aurora, choose **AWS RDS (embedded)** in the TUI or set `sslrootcert` to `aws-rds`; the RDS global bundle is built into the binary and no certificate file is needed. Use `system` (or leave it empty) for providers whose certificates chain to public roots, and a PEM path for a private or per-instance CA such as GCP Cloud SQL's server CA. Set `sslmode` to `require` (encrypted, no verification) or `disable` (no TLS) only when you intentionally want to skip validation. For mutual TLS, also set **Client cert** (`sslcert`) and **Client key** (`sslkey`).

A tunneled profile with `allow`, `prefer`, `require`, or `disable` must explicitly enable **Insecure tunnel TLS**. Prefer `verify-full`; use `verify-ca` only when hostname verification is impossible.

## Cursor wiring

The supported path is the stdio bridge. Merge [`examples/cursor-mcp.json`](examples/cursor-mcp.json) into your MCP settings:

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

`querion connect` finds or starts the daemon, verifies the daemon nonce, reads the MCP token from `~/.querion/tokens.json` (`0600`, override with `QUERION_TOKEN_FILE`) in Personal edition or from `QUERION_CLIENT_ID`/`QUERION_CLIENT_SECRET` (or `QUERION_TOKEN`) in Commercial edition, mirrors the tool list over stdio, and forwards calls. On a backend loss it returns a definitive error for the in-flight call and reconnects for subsequent calls; writes are never replayed.

For a direct HTTP host, use `querion endpoint --json` for the URL. In Personal edition, read the MCP token from `~/.querion/tokens.json` (`0600`, field `mcp`; override the path with `QUERION_TOKEN_FILE`) yourself. In Commercial edition, create a per-user MCP `client_id` and `client_secret` from your account and send them as HTTP Basic credentials or as a Bearer `client_id:client_secret` token (a session bearer token also works for MCP). Querion does not print tokens. The daemon binds loopback only and checks the exact `Host` and port.

## MCP tools

| Tool | Description |
|------|-------------|
| `list_schemas` | Schemas visible to the role |
| `list_tables` | Tables in a schema (`schema` defaults to `public`) |
| `describe_table` | Columns, types, nullability, primary key |
| `execute_read_query` | Single `SELECT` / `EXPLAIN` |
| `execute_write_query` | `INSERT` / `UPDATE` / `DELETE` when `allow_writes` is true |
| `list_profiles` | IDs, names, engine, database, write policy, row cap, effective access level, enabled state, generation; never secrets |

DDL is always rejected. Multi-statement SQL is rejected. Multi-statement detection ignores comments, quoted strings, and dollar-quoted bodies; `SELECT ... INTO` and `FOR UPDATE`/`FOR SHARE` are treated as writes, and data-modifying CTEs are classified as writes. Unknown-profile errors list the available names; Commercial edition limits that list to connections the caller can access.

## Refresh behavior

Saving a connection in the TUI or CLI writes the store and immediately applies the saved revision to the daemon. A successful save therefore increments the generation without a separate refresh step. If the apply fails, the TUI reports it and leaves the change marked as unapplied so `r` can retry; the CLI returns an error saying the save succeeded but the daemon was not updated.

The two-phase preview/apply path remains for external edits and manual recovery:

1. Preview decrypts and validates the whole store, then returns the revision, content hash, and per-profile diff. Nothing is swapped.
2. Apply requires both the preview revision and content hash. A stale value returns a conflict and keeps the last good generation.

Profiles carry an immutable `id`; `name` is a unique mutable label. Renaming a profile does not change its identity, and the TUI keeps its selection on the same connection when another TUI renames it. Unchanged profiles keep their live sessions and resolved credentials; restart the daemon or change the profile to re-resolve `${ENV}` or Secrets Manager.

Queries lease their connection runtime instead of holding the manager lock for the whole query, so status, unrelated profiles, and reload preparation are not blocked by a slow query. Reload waits only for leases on changed or removed runtimes to drain before closing them; pools close before tunnels. The store schema is version 2; a version 1 store is rejected and must be recreated.

## Tests

```bash
go test ./...
go test -race ./...
# Frontend typecheck and production build (also regenerates internal/ui/dist)
cd frontend && npm run typecheck && npm run build
# Full embedded build
make build
```

Integration tests (Postgres required):

```bash
docker compose -f docker-compose.test.yml up -d
export TEST_PG_INTEGRATION=1
export TEST_PG_HOST=127.0.0.1
export TEST_PG_PORT=54329
export TEST_PG_USER=postgres
export TEST_PG_PASSWORD=postgres
export TEST_PG_DATABASE=postgres
go test -tags=integration ./...
```

## Security notes

- Personal edition daemon tokens live in `~/.querion/tokens.json` at `0600` (override with `QUERION_TOKEN_FILE`) and are written atomically; corrupt files are reported rather than overwritten. The daemon descriptor carries only the token generation. Commercial edition does not write Personal tokens: MCP uses per-user `client_id`/`client_secret` credentials (stored server-side as SHA-256 hashes, shown once), and control endpoints require `QUERION_TOKEN`.
- The default SQLite store is plaintext at `0600`. Enable encryption when the database may be backed up, synced, or read by another OS user. Encryption protects profile payloads at rest; it does not stop malware running as you, which can ask the local key file or the daemon.
- Inline plaintext passwords require an explicit per-entry confirmation. Prefer `${ENV}` or Secrets Manager references.
- MCP transcripts may contain query results; treat dev databases accordingly.
- The web dashboard login URL contains a single-use token; keep it private. The session cookie is `HttpOnly` and same-origin, mutating requests require the `X-Querion-UI` header, and the exact host/port must match the configured listener. Avoid wildcard binds unless you intentionally expose the daemon and dashboard to other hosts on the network.

## Architecture and extending

Querion composes three independent axes: **driver**, **authentication strategy**, and **transport**, with TLS as a driver input. The manager opens a transport, authenticates, then calls the driver; it does not contain per-cloud connection logic.

The web dashboard source lives in `frontend/` (React, TypeScript, Vite). Vite builds production assets into `internal/ui/dist`, and `internal/ui/embed.go` embeds that directory with `go:embed`. When `server.Options{UI: true}` is set, `internal/server` creates the dashboard server and calls `webui.Register(mux)` on the daemon's existing `http.ServeMux`, so the UI, MCP endpoint, `/health`, and control API share one listener, authentication model, host guard, and shutdown lifecycle. `querion ui` and `querion serve --ui` both set this option; other daemon entry points do not.

See **[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)** for the contracts and composition matrix. Engines, authentication plugins, and transports register via `internal/registry` and are wired in `internal/builtin/builtin.go`. See **[docs/EXTENDING.md](docs/EXTENDING.md)** for plugin examples.

For the product direction — hosted MCP gateway, SSO caller identity, and the database control plane — see **[docs/PRODUCT.md](docs/PRODUCT.md)** and the proposals under **[docs/proposals](docs/proposals/README.md)**.
