# querion

Querion is a local PostgreSQL, MySQL, ClickHouse, and OpenSearch connection manager and [Model Context Protocol](https://modelcontextprotocol.io/) server for Cursor and other MCP hosts. It ships one binary with a TUI, a long-lived loopback HTTP daemon, and a stdio bridge. Agents explore PostgreSQL/MySQL/ClickHouse schemas and run `SELECT`/`EXPLAIN` by default, with opt-in DML per connection; OpenSearch connections expose Query DSL, document, index, cluster, snapshot, and plugin-gated operations with mutations blocked by default.

## Requirements

- Go 1.27+ to build
- Node.js 20.19+ and npm are required only when developing or rebuilding the embedded web dashboard; released Go builds and tests use the committed `internal/ui/dist` assets and do not need Node.js at runtime
- PostgreSQL and/or OpenSearch reachable from your machine (OpenSearch 1.x/2.x, AWS OpenSearch Service, or AWS OpenSearch Serverless)
- Local `0600` files under `~/.querion` for Personal daemon tokens, optional store encryption keys, and Personal password credentials (created on demand; no OS keychain is used)
- A PostgreSQL 12+ database when using the optional Personal PostgreSQL store (`QUERION_PERSONAL_STORE_URL`) instead of local SQLite
- For AWS-backed profiles: named profiles in `~/.aws/credentials` / `~/.aws/config`; the Docker image bundles [AWS CLI v2](https://docs.aws.amazon.com/cli/), the [Session Manager plugin](https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html), and the Amazon RDS CA bundle in its system trust store (so the default `system` CA source verifies RDS endpoints), while local CLI/TUI runs need them installed on the host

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

## Run end-to-end with Docker

The `Dockerfile` uses a three-stage build: Node builds the embedded React dashboard, Go builds a stripped static binary with the freshly built assets, and the runtime image contains only that binary plus `ca-certificates` on Alpine. No Node, npm, Go toolchain, source tree, or `node_modules` is shipped in the final image. The container runs as non-root UID `10001` and persists state in `/home/querion/.querion`.

### Docker Compose quick start (Querion + PostgreSQL store)

`docker-compose.yml` runs only the services required for Querion: the Querion daemon/dashboard and its PostgreSQL Personal connection store. Add your own target databases from the dashboard or CLI.

```bash
# Build images and start Querion with its PostgreSQL store.
docker compose up --build -d

# Follow startup logs and wait for health checks.
docker compose logs -f querion

# Open the dashboard (Personal edition, QUERION_PERSONAL_AUTH=none by default).
open http://localhost:8080
```

| Service | Address from host | Address from Querion container |
|---|---|---|
| Querion UI/API/MCP | `http://localhost:8080` | `http://127.0.0.1:8080` |
| PostgreSQL 16 (Querion store) | `localhost:5432` | `postgres:5432` (db/user/password: `querion` / `querion` / `querion`) |

Optional environment overrides: `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`.

### Docker Compose quick start (Querion + SQLite)

To run only Querion with the local SQLite store, use `docker-compose.sqlite.yml`. No PostgreSQL service is started; connection profiles live in the `querion-data` volume at `/home/querion/.querion/connections.db`. Both Compose files also mount the `querion-aws` volume at `/home/querion/.aws` so AWS shared profiles managed from the dashboard persist across container recreation.

```bash
docker compose -f docker-compose.sqlite.yml up --build -d
```

Keep the `querion-data` volume if you want SQLite connections to survive container or pod recreation.

> Keep the Querion container port mapped as `8080:8080` (the host guard validates the request host and port; mapping a different host port to container port `8080` is rejected).

To enable the Personal password screen instead of open local access:

```bash
export QUERION_PERSONAL_AUTH=password
docker compose up -d
docker compose exec querion querion auth setup --username admin --password 'change-me'
```

### Publishing a public Docker image

The repository includes `.github/workflows/docker-publish.yml`, which automatically version-bumps and publishes a multi-architecture image (`linux/amd64` and `linux/arm64`) to Docker Hub. Build stages are discarded so only the static binary and Alpine runtime are pushed.

One-time setup:

1. Create a **public** repository on [Docker Hub](https://hub.docker.com/), for example `ghrushneshr25/querion`.
2. Create a Docker Hub access token with **Read & Write** permission.
3. In the GitHub repository, open **Settings → Secrets and variables → Actions** and add:
   - `DOCKERHUB_USERNAME` — your Docker Hub username
   - `DOCKERHUB_TOKEN` — the access token
   - Optional variable `DOCKERHUB_REPOSITORY` if the repository is not `<username>/querion`
4. Ensure GitHub Actions can push the version-bump commit and tag to `main` (the workflow uses the built-in `GITHUB_TOKEN` with `contents: write`; adjust branch protection if it blocks `github-actions[bot]`).

Automatic releases:

- **Every push to `main`** runs the workflow. It bumps the patch version in `internal/version/version.go`, `frontend/src/version.ts`, `frontend/package.json`, and `frontend/package-lock.json`, builds and pushes the image, then commits `chore(release): vX.Y.Z [skip ci]` and pushes the matching `vX.Y.Z` tag.
- **Minor or major bumps:** open **Actions → Publish Docker image → Run workflow**, choose `patch`, `minor`, or `major`, and run it from `main`.
- **Manual tags:** pushing an existing `vX.Y.Z` tag that matches `internal/version/version.go` publishes that exact version without bumping.
- Local version bump helper: `python3 scripts/bump_version.py patch|minor|major|X.Y.Z`.

Each release publishes `X.Y.Z`, `X.Y`, `X`, `latest`, and `sha-*` tags. After the first successful run, confirm the Docker Hub repository visibility is **Public**; anonymous pulls then work everywhere:

```bash
docker pull ghrushneshr25/querion:latest
docker run --rm -p 8080:8080 \
  -v querion-data:/home/querion/.querion \
  ghrushneshr25/querion:latest
```

To use a published version with the bundled Compose services instead of building locally:

```bash
docker pull ghrushneshr25/querion:<version>
QUERION_IMAGE=ghrushneshr25/querion:<version> docker compose up -d --no-build
```

Do not put credentials or `.querion` store data in the image; runtime state belongs in the mounted volume. The workflow requires the two Docker Hub secrets above and never embeds them in the image.

### Standalone Docker image

```bash
docker build -t querion:local .

# Run the dashboard/daemon on port 8080 with persistent state.
docker run --rm --name querion -p 8080:8080 \
  -v querion-data:/home/querion/.querion \
  querion:local

# Or run CLI commands against the same image (persist the volume for reuse).
docker run --rm -v querion-data:/home/querion/.querion querion:local connections list --json
docker run --rm -i -v querion-data:/home/querion/.querion querion:local serve --stdio
```

The default container command is `querion ui --host 0.0.0.0 --port 8080 --no-open`. Override it by appending another command to `docker run` or editing `command:` in Compose.

Stop and remove demo data with `docker compose down -v`. The Compose credentials are for local development only; use strong credentials for shared environments.

## First run

```bash
querion
```

This ensures one detached daemon is running, then opens the TUI. On a fresh machine the TUI asks for the first connection. Saving a connection applies it immediately; there is no separate refresh step. New connections are tested before they are written; uncheck **Test before save** in the form or pass `--skip-test` to the CLI to override that validation. Closing the TUI leaves the daemon and agent sessions running.

`querion` starts the daemon with an ephemeral port and records it in `~/.querion/server.json`. Use `querion serve --http` for a foreground daemon; it defaults to `127.0.0.1:7777`. Add `--ui` to mount the embedded web dashboard on that same HTTP listener (`querion serve --ui --port 8080`); the dashboard stays disabled unless `--ui` is passed. For a host that cannot run the bridge, `querion serve --stdio` runs the standalone stdio server against the same store. `--stdio` cannot be combined with `--http` or `--ui`.

## TUI

`querion` opens a full-screen terminal application. It uses the alternate screen buffer, a persistent header with daemon/store/encryption state, a connection list, a detail pane, and a contextual footer.

```text
 querion  v0.3.0                  ● daemon online · gen 3 · store ready · enc off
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

The page shows connections as cards with search, transport filters, and sorting. Click a card to open its details and edit, clone, remove, or test it. **Clone** opens the connection editor prefilled from the source profile (with a new name and ID); stored inline passwords and API keys are copied server-side when you save, so you can change only the fields you need.

Personal edition records MCP tool requests, SQL/MySQL/ClickHouse query executions (including fingerprints, timing, rows, and query text subject to the query text mode in Settings), and denied operations in the shared `requests`, `query_executions`, and `audit_events` tables (PostgreSQL when `QUERION_PERSONAL_STORE_URL` is set, otherwise SQLite at `~/.querion/activity.db`). The **Activity** and **Query History** pages in the sidebar read these tables; queries are shown in Overview, Activity Explorer, and query execution detail views. The connection editor renders its fields dynamically from `GET /api/integrations`, which returns the registered integration catalog with each provider's default profile, sections, and field schema (types, options, defaults, conditions, and secret/env-ref handling); adding or changing integration fields does not require frontend changes. OpenSearch connections open a dedicated workspace with capability discovery and tabs for Query DSL, Index Explorer, Documents, Mappings, Aliases, Templates, Data Streams, Pipelines, Cluster, Snapshots, Security, Advanced operations, Audit history, and Configuration; write actions are disabled in read-only mode and when the caller lacks the matching capability. The editor preserves the legacy fields: engine/host/port/database/user, SSL mode, CA source (`system`, embedded `aws-rds`, or custom CA path), client certificate and key, inline secret with separate environment-reference input, AWS Secrets Manager and IAM settings, and AWS SSM tunnel parameters. It can add, edit, remove, test, and apply connections, uses the same store revision/fingerprint CAS rules, and auto-applies successful saves to the daemon.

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

In Personal edition, connections live in the SQLite database `~/.querion/connections.db` inside a `0700` directory by default. The database file is `0600` (its WAL/SHM sidecars are kept `0600` too).

### Personal PostgreSQL store

Set `QUERION_PERSONAL_STORE_URL` to a PostgreSQL connection string to store Personal connection profiles, credentials, and metadata in PostgreSQL instead of the local SQLite file. This keeps connections available when the container, pod, or `~/.querion` volume is recreated or deleted:

```bash
export QUERION_PERSONAL_STORE_URL='postgres://querion:secret@db.example.com:5432/querion?sslmode=require'
querion serve --ui --host 0.0.0.0 --port 8080
```

The bundled `docker-compose.yml` already configures this PostgreSQL store automatically when run with `docker compose up --build -d`.

The daemon, `querion ui` / `serve`, CLI commands, TUI, stdio mode, and embedded web dashboard all use the same configured store. The PostgreSQL store creates and manages its own tables (`personal_store_meta` and `personal_store_profiles`) automatically and does not require the Commercial platform schema or migrations. Multiple Querion instances configured with the same URL share the store with revision/fingerprint conflict detection. Connection writes are serialized with a PostgreSQL advisory lock.

The local `~/.querion` directory is still used for runtime files such as the daemon descriptor (`server.json`), Personal daemon tokens (`tokens.json`), `personal-auth.json`, logs, the start lock, and optional store encryption keys; those are recreated or configured separately after a volume loss. If you enable store encryption with a PostgreSQL store, keep the key directory (`QUERION_KEY_DIR`) outside the ephemeral volume or back it up, because encrypted payloads cannot be read without the key. Without `QUERION_PERSONAL_STORE_URL`, Personal edition uses the SQLite store below.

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
| `querion opensearch <operation> <connection>` | Execute a registered OpenSearch operation; `opensearch operations` lists operations, aliases include `search`, `health`, `indices`, `mappings`, `aliases`, `templates`, `pipelines`, `data-streams`, `snapshots`, `users`, `roles`, `role-mappings` |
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

### Connection keepalive and automatic recovery

The daemon pings each active database connection every 30 seconds to keep idle sessions and SSM port-forward tunnels alive. If a ping fails, an SSM tunnel exits, or a query reports a lost connection, the session is invalidated and re-established automatically in the background with exponential backoff (1 second up to 30 seconds) per attempt. The next request uses the recovered session; an in-flight request still returns its error and is never replayed automatically. New and changed profiles are picked up on the next keepalive pass, and retries stop when the profile is removed or the daemon shuts down.

The daemon also watches the AWS shared profile files (`~/.aws/credentials` and `~/.aws/config`, or `AWS_SHARED_CREDENTIALS_FILE` / `AWS_CONFIG_FILE`) and the SSO token cache every 5 seconds. When a named AWS profile, its `sso-session`, or SSO token cache changes, database sessions and SSM tunnels that depend on that AWS profile are invalidated and reconnected automatically, and cached OpenSearch clients for affected profiles are refreshed. This covers credentials used by SSM tunnels, Secrets Manager, RDS IAM auth, and OpenSearch SigV4 without restarting the daemon.

### Managing AWS profiles from the dashboard

Personal edition includes an **AWS Profiles** page in the sidebar. It reads and writes the container's `~/.aws/credentials` and `~/.aws/config` files directly (`0600` file permissions, `0700` directory) and never returns secret access keys or session tokens in API responses. You can add or update a profile either with individual fields (profile name, access key ID, secret access key, optional session token, region, output, STS regional endpoints) or by pasting an AWS shared-credentials block:

```ini
[578673726487_NonProd-ViewOnlyAccess]
aws_access_key_id=ASIA...
aws_secret_access_key=...
aws_session_token=...
```

The `[section]` name becomes the profile name; pasting a block for an existing profile updates it in place (a missing session token removes the old token). Multiple sections can be pasted at once. Editing and deleting profiles updates both files, and the daemon's AWS profile watcher refreshes dependent connections automatically. The dashboard API is `GET/POST /api/v1/aws/profiles`, `PUT/DELETE /api/v1/aws/profiles/{name}`, and `POST /api/v1/aws/profiles/import`.

### OpenSearch connections

Set `connection.engine` to `opensearch` to add a first-class OpenSearch connection. OpenSearch profiles reuse the same `allow_writes` policy and credential redaction rules as PostgreSQL profiles:

```json
{
  "name": "logs",
  "connection": {
    "engine": "opensearch",
    "endpoint": "https://search.example.us-east-1.es.amazonaws.com",
    "deployment_type": "aws_service",
    "auth_type": "aws_sigv4",
    "request_timeout_seconds": 30,
    "connection_timeout_seconds": 10
  },
  "credentials": {
    "provider": "inline",
    "profile": "prod",
    "region": "us-east-1"
  },
  "allow_writes": false,
  "max_rows": 1000
}
```

- `deployment_type` is `self_managed`, `aws_service`, or `aws_serverless`. Security and ISM features are disabled for `aws_serverless`; plugin features (security, ISM, transform, alerting, anomaly detection, ML/kNN/neural) are discovered from the cluster root endpoint and `/_cat/plugins` and operations are capability-gated before execution.
- `auth_type` is `none`, `basic`, `api_key`, or `aws_sigv4`. Basic auth uses `connection.user` plus `credentials.password` (an `${ENV}` reference is preferred). API key auth uses `credentials.api_key` (also `${ENV}`-aware, stored redacted/encrypted). AWS SigV4 resolves credentials from the shared profile/region or the default AWS credential chain and signs requests with service `es` (or `aoss` for `aws_serverless`).
- `tls_insecure_skip_verify` skips certificate verification for local development only. `sslrootcert` accepts `system`, `aws-rds`, or a PEM path; `sslcert` and `sslkey` configure mTLS.
- Every registered operation is classified as `READ` or `MUTATION`; unknown operations are rejected before contacting OpenSearch. When `allow_writes` is `false` (the default), mutations are rejected locally with a structured `read_only_restriction` error and audited without issuing any request to OpenSearch. POST-based search (`_search`) is a `READ` and remains available on read-only connections.
- Connectivity can be tested with `querion connections test <name>` or `querion opensearch test <connection>`. Connection capabilities and operation audit history are available through REST/MCP and the web workspace.

OpenSearch CLI flags on `connections add`/`edit`: `--engine opensearch --endpoint <url> --deployment-type <type> --auth-type <type>`, `--password-env <ENV>` for basic, `--api-key-env <ENV>` for API key, `--aws-profile`/`--aws-region` for SigV4, `--request-timeout`, `--connection-timeout`, and `--tls-insecure-skip-verify`. The `opensearch` command accepts `--body`, `--file -`, `--index`, repeatable `--param key=value`, and repeatable `--query key=value`.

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

When the store contains at least one OpenSearch profile, additional MCP tools are registered: `opensearch_cluster_info`, `opensearch_cluster_health`, `opensearch_get_cluster_stats`, `opensearch_list_indices`, `opensearch_get_index`, `opensearch_get_mappings`, `opensearch_search`, `opensearch_count`, `opensearch_get_document`, `opensearch_get_aliases`, `opensearch_list_templates`, `opensearch_list_data_streams`, `opensearch_create_index`, `opensearch_delete_index`, `opensearch_create_document`, `opensearch_update_document`, `opensearch_delete_document`, `opensearch_bulk`, `opensearch_update_mapping`, `opensearch_manage_alias`, `opensearch_create_pipeline`, `opensearch_create_snapshot`, `opensearch_restore_snapshot`, `opensearch_operation`, and `opensearch_list_operations`. Mutation tools obey `allow_writes`, RBAC, connection ACLs, and capability gating exactly like REST and CLI calls. Existing SQL-only stores expose the unchanged SQL tool set.

## Refresh behavior

Saving a connection in the TUI or CLI writes the store and immediately applies the saved revision to the daemon. A successful save therefore increments the generation without a separate refresh step. If the apply fails, the TUI reports it and leaves the change marked as unapplied so `r` can retry; the CLI returns an error saying the save succeeded but the daemon was not updated.

The two-phase preview/apply path remains for external edits and manual recovery:

1. Preview decrypts and validates the whole store, then returns the revision, content hash, and per-profile diff. Nothing is swapped.
2. Apply requires both the preview revision and content hash. A stale value returns a conflict and keeps the last good generation.

Profiles carry an immutable `id`; `name` is a unique mutable label. Renaming a profile does not change its identity, and the TUI keeps its selection on the same connection when another TUI renames it. Unchanged profiles keep their live sessions and resolved credentials; updating a profile (including new credentials) closes its existing sessions and re-establishes them immediately with the new configuration, and OpenSearch clients cached for that profile are refreshed on the next operation.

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
- The default SQLite store is plaintext at `0600`. Enable encryption when the database may be backed up, synced, or read by another OS user. Encryption protects profile payloads at rest; it does not stop malware running as you, which can ask the local key file or the daemon. With `QUERION_PERSONAL_STORE_URL`, connection payloads are stored in PostgreSQL with the same optional AES-256-GCM envelope; use a TLS-protected PostgreSQL connection and database access controls, and persist or back up `QUERION_KEY_DIR` if encryption is enabled.
- Inline plaintext passwords require an explicit per-entry confirmation. Prefer `${ENV}` or Secrets Manager references. OpenSearch API keys are treated as inline secrets: they are encrypted/redacted in store snapshots, omitted from state/profile APIs, and never returned in plaintext.
- OpenSearch connection policy (`allow_writes`) is enforced locally before RBAC, capability discovery, or any HTTP request to OpenSearch. Blocked mutations and denied/unknown capability attempts are written to audit/execution history; native OpenSearch permissions are additionally enforced by the cluster.
- MCP transcripts may contain query results; treat dev databases accordingly.
- The web dashboard login URL contains a single-use token; keep it private. The session cookie is `HttpOnly` and same-origin, mutating requests require the `X-Querion-UI` header, and the exact host/port must match the configured listener. Avoid wildcard binds unless you intentionally expose the daemon and dashboard to other hosts on the network.

## Architecture and extending

Querion composes three independent axes: **driver**, **authentication strategy**, and **transport**, with TLS as a driver input. The manager opens a transport, authenticates, then calls the driver; it does not contain per-cloud connection logic.

All provider-specific code now lives under `internal/integrations/` (`database/postgres`, `database/auth/password`, `database/transport/direct`, `search/opensearch`, and `cloud/aws/*`). Shared integration contracts, data models, the canonical audit event schema, centralized authorization/access-mode policy, capability registry, configuration helpers, common error model, and integration registry live under `internal/common/`. See [`internal/common/README.md`](internal/common/README.md) and [`internal/integrations/README.md`](internal/integrations/README.md) for ownership rules, contracts, audit/authorization lifecycle, and the process for adding a new integration. Connection write policy remains the persisted `allow_writes` boolean; read-only/read-write access modes are derived from it, and mutations are denied before provider I/O on read-only connections.

The web dashboard source lives in `frontend/` (React, TypeScript, Vite). Vite builds production assets into `internal/ui/dist`, and `internal/ui/embed.go` embeds that directory with `go:embed`. When `server.Options{UI: true}` is set, `internal/server` creates the dashboard server and calls `webui.Register(mux)` on the daemon's existing `http.ServeMux`, so the UI, MCP endpoint, `/health`, and control API share one listener, authentication model, host guard, and shutdown lifecycle. `querion ui` and `querion serve --ui` both set this option; other daemon entry points do not.

See **[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)** for the contracts and composition matrix. Engines, authentication plugins, and transports register via `internal/registry` and are wired in `internal/builtin/builtin.go`. See **[docs/EXTENDING.md](docs/EXTENDING.md)** for plugin examples.

For the product direction — hosted MCP gateway, SSO caller identity, and the database control plane — see **[docs/PRODUCT.md](docs/PRODUCT.md)** and the proposals under **[docs/proposals](docs/proposals/README.md)**.
