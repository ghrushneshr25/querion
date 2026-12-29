# Querion Integrations

`internal/integrations` contains all provider-specific implementations,
categorized by functional domain. Provider code may import `internal/common`
and its own subpackages; it must not implement independent audit schemas,
authorization engines, capability catalogs, or error models.

## Directory layout

```text
internal/integrations/
├── database/                  # SQL database engines only
│   ├── postgres/              # PostgreSQL driver, dialect, policy, integration metadata
│   │   └── policy/            # SQL classification and read/write/DDL policy
│   ├── mysql/                 # MySQL driver, dialect, policy, integration metadata
│   │   └── policy/            # MySQL SQL classification and read/write/DDL policy
│   └── clickhouse/            # ClickHouse native driver, dialect, policy, integration metadata
│       └── policy/            # ClickHouse SQL classification and read/write/DDL policy
├── search/
│   └── opensearch/            # OpenSearch client, manager, operation registry, audit/auth bridge
│       ├── config/            # OpenSearch-specific typed settings + validation
│       └── manifest/          # Registry/capability registration without store dependencies
├── auth/                      # Credential/authentication strategy plugins
│   ├── password/              # Inline/environment password authentication plugin
│   ├── aws_iam/               # RDS IAM authentication plugin
│   └── aws_secrets_manager/   # AWS Secrets Manager credential plugin
├── transport/                 # Connection transport plugins
│   ├── direct/                # Direct TCP transport plugin
│   └── aws_ssm/               # SSM transport/tunnel plugin
└── cloud/
    └── aws/                   # Shared AWS integration metadata and helpers
        ├── aws.go             # AWS capability/integration metadata
        ├── profiles/          # AWS shared profile reader/fingerprint/watcher
        ├── secrets/           # Secrets resolver/contracts
        ├── awssm/             # AWS Secrets Manager SDK client
        ├── secretjson/        # Secret payload parser helper
        ├── ssm/               # SSM port-forward process/runtime
        └── ssmparams/         # SSM parameter helpers
```

No `internal/integrations/common/` directory exists; all shared infrastructure
is outside `internal/integrations` in `internal/common`.

## Existing integration inventory

| Integration | Category | Package(s) | Shared dependencies | Audit | Authorization | Complexity |
| --- | --- | --- | --- | --- | --- | --- |
| PostgreSQL | Database | `database/postgres`, `database/postgres/policy` | contracts/BaseProvider, models, capabilities, config, errors, registry | Common audit schema (via platform/tools SQL execution ledger) | Common evaluator via platform adapter + SQL dialect policy | Medium |
| MySQL | Database | `database/mysql`, `database/mysql/policy` | contracts/BaseProvider, models, capabilities, config, errors, registry | Common audit schema (via platform/tools SQL execution ledger) | Common evaluator via platform adapter + SQL dialect policy | Medium |
| ClickHouse | Database | `database/clickhouse`, `database/clickhouse/policy` | contracts/BaseProvider, models, capabilities, config, errors, registry | Common audit schema (via platform/tools SQL execution ledger) | Common evaluator via platform adapter + SQL dialect policy | Medium |
| Inline/password auth | Database auth plugin | `auth/password` | common errors, registry | N/A (auth material only) | Connection authorization enforced by platform/tools | Low |
| AWS IAM auth | Database auth plugin | `auth/aws_iam` | common errors/registry; AWS SDK | N/A (auth material only) | Connection authorization enforced by platform/tools | Medium |
| AWS Secrets Manager | Database auth plugin | `auth/aws_secrets_manager`, `cloud/aws/secretjson` | common errors/registry; AWS SDK | N/A (credentials; operations audited by consuming integration) | Authorization enforced by consuming integration/platform | Medium |
| Direct transport | Database transport plugin | `transport/direct` | common registry | N/A | N/A | Low |
| AWS SSM transport | Database transport plugin | `transport/aws_ssm`, `cloud/aws/ssm`, `cloud/aws/ssmparams` | common errors/registry; AWS CLI | N/A (tunnel runtime; operations audited by consuming integration) | Authorization enforced by consuming integration/platform | Medium |
| AWS shared helpers | Cloud | `cloud/aws/aws.go`, `cloud/aws/profiles`, `cloud/aws/secrets`, `cloud/aws/awssm`, `cloud/aws/secretjson` | common errors/registry; AWS SDK | N/A | N/A | Medium |
| OpenSearch | Search | `search/opensearch`, `search/opensearch/config`, `search/opensearch/manifest` | contracts/BaseProvider, models, audit, authorization, capabilities, config, errors, registry | Common `audit.Event` via `audit.BuildEvent` + `audit.Persister` (`platform.App`/`MemoryPersister`) | Common evaluator via platform authorization + common access-mode read-only block; per-operation capability gating | High |

All connection-capable providers (`postgres`, `mysql`, `clickhouse`, `opensearch`) and supporting
cloud provider metadata (`aws`) implement `contracts.Provider` via
`contracts.BaseProvider`, register capability descriptors and provider
metadata in package `init`, and are blank-imported from `internal/builtin`.
Supporting auth/transport plugins register their legacy plugin contracts in
their own `init` while sharing common errors and the registry; they are not
standalone connection engines.

## Dynamic connection editor schema

Connection providers publish `models.Integration.Fields` and
`models.FormSection` metadata alongside their provider metadata:

- `postgres`: connection fields, credential-provider conditional fields
  (`inline`, `aws_secrets_manager`, `aws_iam`), access policy, and an optional
  SSM transport group.
- `mysql`: MySQL host/port/database fields, TLS fields, inline/environment
  password authentication, and the shared read-only/read-write access policy.
- `clickhouse`: native protocol host/port/database fields, TLS fields,
  inline/environment password authentication, and the shared read-only/read-write
  access policy.
- `opensearch`: endpoint/deployment/TLS/timeout fields, authentication-type
  conditional fields (`none`, `basic`, `api_key`, `aws_sigv4`), AWS fields,
  and read-only/read-write (`allow_writes`) select.
- `aws`: supporting cloud provider metadata with
  `supports_connections=false`; no connection form fields.

The editor fetches `GET /api/integrations`, which returns the integration list
with `default_profile`, `sections`, and `fields`. Frontend code renders field
types/options/defaults/conditions generically; adding a new connection
integration or changing its fields only requires backend schema metadata.
Field conditions support `equals`, `not_equals`, `in`, `not_in`, `truthy`, and
`exists` under `all`/`any` groups; secret fields support `env_ref` and
`clear_when_hidden`, and optional sections declare `optional_group` and
`optional_check` paths.

## Provider ownership boundaries

Each integration owns:

- Provider client/connection setup, pooling, timeouts, TLS, and cleanup.
- Provider-specific request/response formatting and error translation into
  `common/errors`.
- Provider configuration structs/defaults/validation (for OpenSearch:
  `search/opensearch/config`).
- Operation registry/classification and capability discovery hints.
- Provider-specific metadata in structured `metadata` fields, never as a
  separate audit schema.

Common infrastructure owns integration metadata registration, contracts,
models, audit schema/builder/persister interfaces, authorization evaluation,
capability descriptors/discovery normalization, configuration helpers/secret
redaction, error taxonomy, and registry discovery.

## Registration process

1. Implement `contracts.Provider` (usually via `contracts.BaseProvider`).
2. Register capability descriptors with `capabilities.RegisterDefault` and the
   provider with `registry.RegisterIntegration` from package `init`.
3. Keep registration metadata/capability code independent from application
   persistence packages if that would create an import cycle (OpenSearch uses
   the `manifest` subpackage for this reason).
4. Add a blank import to `internal/builtin/builtin.go` so production binaries
   and tests that import `builtin` discover the integration.
5. Optionally implement execution/connection contracts through small adapters
   (`opensearch.ExecutorAdapter`, `opensearch.ConnectionAdapters`).

Example skeleton:

```go
package myintegration

func init() {
    capabilities.RegisterDefault(capabilities.Descriptor{
        ID: "my.read", Name: "Read", IntegrationID: "my", DefaultAvailable: true,
    })
    registry.RegisterIntegration(&contracts.BaseProvider{
        Info: models.Integration{
            ID: "my", Name: "My Integration",
            Category: models.CategorySearch, Provider: "my",
            Version: version.Version, Capabilities: []string{"my.read"},
            ConfigSchema: commonconfig.SchemaVersion,
        },
        ValidateFn: func(ctx context.Context, cfg models.IntegrationConfig) []commonconfig.ValidationIssue {
            return nil
        },
    })
}
```

Do not modify existing integration implementations when adding a provider.

## Audit and authorization integration

- Every operation must be classified as `READ` or `MUTATION` (or `UNKNOWN`,
  which is denied by default). Unknown operation names are rejected.
- Connection write policy is the persisted `allow_writes` boolean; access mode
  is derived as `read_only`/`read_write` via `common/authorization`.
- Authorization must run before provider I/O. Denied attempts must be audited
  with standard event types (`operation.denied`, `authorization.evaluated`)
  and structured authorization metadata.
- Construct audit events with `audit.BuildEvent`/`audit.Builder`; publish or
  persist via `audit.Publisher`/`audit.Persister`. Never create another event
  struct or include credentials/tokens/API keys in metadata.
- OpenSearch enforces read-only blocking before any HTTP request, then
  evaluates platform RBAC/ACLs through the common evaluator, then capability
  discovery/gating, then executes once, then records the common audit event.

## Configuration conventions

- Generic configuration helpers and redaction live in `common/config`.
- Provider-specific typed settings live in the integration package. OpenSearch
  uses `search/opensearch/config` for defaults and validation and is invoked by
  `internal/config` as the persisted compatibility envelope.
- Secrets are represented as references (for example `${ENV}`) wherever
  possible and are redacted from logs, state, API responses, audit metadata,
  and conflict output. `allow_writes` defaults to `false`.

## Error translation

Translate provider/network errors to `common/errors` kinds such as
`connection_failure`, `authentication_failure`, `authorization_failure`,
`read_only_restriction`, `invalid_query`, `timeout`, `rate_limited`,
`capability_unavailable`, or `validation`. Preserve the original cause with
`errors.Wrap`/`Cause` for internal debugging while exposing a safe message and
HTTP mapping to consumers. Do not leak URLs with credentials, headers, tokens,
or raw provider payloads containing secrets.

## Testing requirements

Each integration should test registration/metadata, configuration validation,
connection lifecycle/health, capability discovery, operation execution and
classification, error translation, audit event generation/schema compliance,
authorization/read-only enforcement, unknown-operation denial, and secret
redaction. OpenSearch tests use `httptest` mock servers and verify read-only
mutations never reach the provider. PostgreSQL policy and driver tests live in
their integration packages; end-to-end tests cover mock engines/transports.
