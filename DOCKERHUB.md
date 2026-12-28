# Querion

**PostgreSQL and OpenSearch connection manager and MCP server for AI coding agents.**

Querion is a single self-contained container that gives Cursor and other MCP-compatible hosts a safe way to explore databases, inspect schemas, and run queries. It bundles an embedded web dashboard, a CLI, a TUI, a loopback HTTP daemon, and a stdio MCP bridge.

Connections are **read-only by default**. Writes are opt-in per connection, and every query or mutation is classified and guarded before it reaches your database. Connection profiles, including credentials, are encrypted or stored using your configured backend.

---

## Quick start

```bash
docker run -d --name querion \
  -p 8080:8080 \
  -v querion-data:/home/querion/.querion \
  -v querion-aws:/home/querion/.aws \
  ghrushneshr25/querion:latest
```

Manage named AWS shared profiles (`~/.aws/credentials` and `~/.aws/config`) from the **AWS Profiles** page in the Personal dashboard, or mount your own `/home/querion/.aws` directory. Profiles can be entered field-by-field or pasted as an AWS shared-credentials INI block.

Open the dashboard:

```text
http://localhost:8080
```

Keep the port mapped as `8080:8080`. The daemon validates the request host and port, so mapping a different host port to container port `8080` is rejected.

---

## Persist connections in PostgreSQL

By default, connection profiles live in SQLite at `/home/querion/.querion/connections.db`. To keep connections when the container or volume is recreated, point Querion at PostgreSQL:

```bash
docker run -d --name querion \
  -p 8080:8080 \
  -e QUERION_PERSONAL_STORE_URL='postgres://querion:querion@postgres:5432/querion?sslmode=disable' \
  -v querion-data:/home/querion/.querion \
  ghrushneshr25/querion:latest
```

Querion creates and manages its own tables automatically:

- `personal_store_meta`
- `personal_store_profiles`

No platform migrations are required for Personal edition.

### Docker Compose examples

Run Querion with its PostgreSQL Personal store:

```yaml
services:
  querion:
    image: ghrushneshr25/querion:latest
    ports:
      - "8080:8080"
    environment:
      QUERION_EDITION: personal
      QUERION_PERSONAL_STORE_URL: "postgres://querion:querion@postgres:5432/querion?sslmode=disable"
    volumes:
      - querion-data:/home/querion/.querion
      - querion-aws:/home/querion/.aws
    depends_on:
      postgres:
        condition: service_healthy

  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_USER: querion
      POSTGRES_PASSWORD: querion
      POSTGRES_DB: querion
    volumes:
      - postgres-data:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U querion -d querion"]
      interval: 5s
      timeout: 3s
      retries: 20

volumes:
  querion-data:
  querion-aws:
  postgres-data:
```

Or run with SQLite only:

```yaml
services:
  querion:
    image: ghrushneshr25/querion:latest
    ports:
      - "8080:8080"
    environment:
      QUERION_EDITION: personal
      QUERION_PERSONAL_STORE_URL: ""
    volumes:
      - querion-data:/home/querion/.querion
      - querion-aws:/home/querion/.aws

volumes:
  querion-data:
  querion-aws:
```

---

## Features

- **PostgreSQL support** — schema discovery, `SELECT` / `EXPLAIN`, opt-in DML, DDL rejection, TLS verification, embedded AWS RDS CA bundle, client certificates, IAM auth, Secrets Manager credentials, and SSM tunnels.
- **OpenSearch support** — Query DSL, document operations, index and mapping management, aliases, templates, data streams, pipelines, cluster health, snapshots, and plugin-gated operations.
- **MCP tools** — ready-to-use tools for agents to list schemas, inspect tables, run read queries, and perform opt-in mutations.
- **Web dashboard** — React dashboard embedded in the same binary, served by the daemon on port `8080`.
- **Multiple interfaces** — CLI, TUI, embedded dashboard, HTTP MCP endpoint, and stdio MCP bridge.
- **Safe defaults** — read-only connections by default, secret redaction, structured errors, local capability enforcement, and revision/fingerprint conflict detection.
- **Flexible credentials** — environment references, AWS Secrets Manager, inline secrets with confirmation, and optional AES-256-GCM encryption at rest.
- **Durable storage** — local SQLite volume or external PostgreSQL store for pod/volume-safe persistence.

---

## Configuration

| Variable | Default | Description |
|---|---|---|
| `QUERION_EDITION` | `personal` | Deployment edition. The published image runs Personal edition. |
| `QUERION_PERSONAL_AUTH` | `none` | Dashboard auth mode: `none` or `password`. |
| `QUERION_PERSONAL_AUTH_FILE` | `/home/querion/.querion/personal-auth.json` | Path to Personal password credentials. |
| `QUERION_PERSONAL_STORE_URL` | empty | Optional PostgreSQL connection URL for the Personal store. Empty uses SQLite. |
| `QUERION_KEY_DIR` | `/home/querion/.querion/keys` | Directory for optional store encryption keys. |
| `QUERION_TOKEN_FILE` | `/home/querion/.querion/tokens.json` | Personal daemon token file. |
| `POSTGRES_USER` / `POSTGRES_PASSWORD` / `POSTGRES_DB` | `querion` | Defaults used by the bundled Compose examples. |

### Enable dashboard password auth

```bash
docker run -d --name querion \
  -p 8080:8080 \
  -e QUERION_PERSONAL_AUTH=password \
  -v querion-data:/home/querion/.querion \
  -v querion-aws:/home/querion/.aws \
  ghrushneshr25/querion:latest

docker exec querion querion auth setup \
  --username admin \
  --password 'change-me'
```

---

## Useful commands

```bash
# List connections
docker exec querion querion connections list --json

# Add a PostgreSQL connection
docker exec querion querion connections add \
  --name local-postgres \
  --host your-db-host --port 5432 --database app \
  --user app_user --password-env PGPASSWORD

# Add an OpenSearch connection
docker exec querion querion connections add \
  --name logs \
  --engine opensearch --endpoint https://your-opensearch:9200 \
  --deployment-type self_managed --auth-type basic --password-env OPENSEARCH_PASSWORD

# Run the stdio MCP server in a one-off container
docker run --rm -i \
  -v querion-data:/home/querion/.querion \
  ghrushneshr25/querion:latest serve --stdio
```

---

## Image details

- **Architectures:** `linux/amd64`, `linux/arm64`
- **Base runtime:** Alpine Linux with `ca-certificates` (including the embedded Amazon RDS CA bundle), AWS CLI v2, and the Session Manager plugin for SSM port-forward tunnels
- **User:** non-root UID `10001`
- **Exposed port:** `8080`
- **Persistent volumes:** `/home/querion/.querion` (state) and `/home/querion/.aws` (dashboard-managed AWS shared profiles)
- **Default command:** `querion ui --host 0.0.0.0 --port 8080 --no-open`
- **Tags:** `latest`, `X`, `X.Y`, `X.Y.Z`, and `sha-*`

---

## Security notes

- The default image starts with `QUERION_PERSONAL_AUTH=none` for easy local access. Enable `password` auth or place the container behind your own authentication proxy before exposing it to untrusted networks.
- Connections are read-only unless `allow_writes=true` is set for that connection.
- Never bake credentials into images. Use environment references or a secret manager.
- If you enable store encryption with a PostgreSQL store, persist `QUERION_KEY_DIR` outside the ephemeral container volume or back it up separately. Encrypted payloads cannot be read without the key.
- Avoid exposing port `8080` publicly unless you intentionally want the dashboard, API, and MCP endpoint reachable.

---

## Links

- **Source code:** https://github.com/ghrushneshr25/querion
- **Documentation:** https://github.com/ghrushneshr25/querion#readme
- **Issues:** https://github.com/ghrushneshr25/querion/issues
- **License:** Apache-2.0
