# Querion Common Integration Infrastructure

`internal/common` owns every provider-independent building block shared by
Querion integrations. Integration implementations live under
`internal/integrations` and depend on `internal/common`; `internal/common` never
imports an integration or application persistence package.

## Package map

| Package | Responsibility |
| --- | --- |
| `contracts` | Small, composable interfaces for integrations, connections, capability discovery, configuration validation, and operation execution |
| `models` | Shared integration, connection, operation, metadata, health, and access-mode data models |
| `audit` | One canonical audit event schema, event types/statuses, builder, validator, enrichment, publisher/persister interfaces, recorder, and bounded in-memory persister |
| `authorization` | Single authorization evaluator, capability/scope catalog, ACL levels, access mode helpers, operation classification |
| `capabilities` | Capability descriptors, capability registry, plugin/deployment feature evaluation, and normalized discovery results |
| `config` | Generic integration configuration envelope helpers, validation issues/validators, secret references, and recursive secret redaction |
| `errors` | Standard error model with kinds, categories, codes, HTTP status mapping, safe messages, and preserved causes |
| `registry` | Centralized integration registry plus the existing database/auth/transport plugin registries |

## Dependency rules

1. Integrations may import `internal/common`.
2. `internal/common` must never import `internal/integrations` or provider code.
3. Integrations must not directly import another integration; cross-domain
   concerns use contracts and common models.
4. Shared audit, authorization, capability, configuration, and error models
   live only in `internal/common`.
5. Provider-specific clients, request/response handling, configuration structs,
   and error translation stay inside the integration package.
6. Application packages (`server`, `cli`, `mcp`, `platform`, `tools`, `db`)
   consume integrations through contracts/registry or wiring, never by
   duplicating common logic.

## Common contracts

- **Integration contracts** (`contracts/integration.go`): `MetadataProvider`,
  `CapabilityProvider`, `ConfigValidator`, `Initializable`, `Closable`, and
  `Integration`.
- **Connection contracts** (`contracts/connection.go`): `Connection`,
  `ConnectionFactory`, `ConnectionValidator`, `HealthChecker`,
  `CapabilityDiscoverer`, and `ConnectionResolver`.
- **Execution contracts** (`contracts/executor.go`): `OperationExecutor`,
  `OperationClassifier`, `OperationCatalog`, `OperationValidator`, and
  `ConfigurableExecutor`.
- **Provider contract** (`contracts/provider.go`): `Provider` and
  `BaseProvider`, which lets simple integrations implement only the hooks they
  need.

Models in `common/models` intentionally contain no provider-specific
configuration fields. Secret-bearing values never appear in `Connection`
metadata.

## Integration registry

`internal/common/registry` provides both the centralized integration registry
and the existing plugin registries used by the SQL stack.

Integration registry operations:

- `RegisterIntegration(provider)` — explicit duplicate handling (identical
  re-registration is idempotent; conflicting duplicates panic).
- `Integration(id)` / `Integrations()` — deterministic lookup and sorted
  metadata discovery.
- `IntegrationsByCategory(category)` and `IntegrationsByProvider(provider)`.
- `IntegrationCapabilities(id)` — synchronizes provider descriptors into the
  common capability registry.
- `ValidateIntegrationConfig(ctx, id, cfg)` and
  `InitializeIntegration(ctx, id, cfg)`.

Adding a new integration requires implementing `contracts.Provider` (for
example embedding `contracts.BaseProvider`), registering it in package `init`,
and blank-importing the package from `internal/builtin`. No existing
integration needs to be modified.

```go
func init() {
    capabilities.RegisterDefault(capabilities.Descriptor{
        ID: "my.search", Name: "Search", IntegrationID: "my-provider",
    })
    registry.RegisterIntegration(&contracts.BaseProvider{
        Info: models.Integration{
            ID: "my-provider", Name: "My Provider",
            Category: models.CategorySearch, Provider: "my-provider",
            Version: version.Version,
            Capabilities: []string{"my.search"},
            ConfigSchema: commonconfig.SchemaVersion,
        },
    })
}
```

## Canonical audit schema

`internal/common/audit` is the only audit event schema in Querion. It defines:

- **Event identification**: `event_id`, `event_type`, `audit_schema_version`,
  `event_version`, `timestamp`, `correlation_id`, `request_id`, `execution_id`.
- **Actor**: flat compatibility columns plus the `actor` block (user ID,
  subject, username, email, display name, client ID, roles, authentication
  context).
- **Connection**: `connection_id`, `connection_name`, integration category,
  integration type, provider.
- **Operation**: operation ID/name/category, resource, action, status,
  duration, error code/message.
- **Request**: query text/payload, normalized metadata, query fingerprint,
  client IP, user agent.
- **Authorization**: configured access mode, requested operation, decision,
  reason, allowed/denied flag, mutating flag, error code.
- **Extensions**: structured `metadata`/`extended` attributes. Secrets are
  recursively redacted before construction or persistence.

Standard event types include `connection.created`, `connection.updated`,
`connection.deleted`, `connection.validated`, `connection.established`,
`connection.disconnected`, `operation.requested`, `operation.executed`,
`operation.failed`, `operation.denied`, `authorization.evaluated`, and
`configuration.changed`. Standard statuses are `success`, `failure`, `denied`,
and `pending` (legacy `running`/`in_progress` are normalized to `pending`).

### Event lifecycle

1. Integration builds an `audit.Input` and calls `audit.BuildEvent` (or the
   fluent `audit.Builder`). Construction is independent of persistence.
2. `Validate` checks required schema invariants.
3. `Sanitize`/`Normalize` apply schema defaults, redaction, timestamps,
   identifiers, and structured blocks.
4. Enrichers add shared deployment/integration metadata.
5. Publishers send events to streams/transports.
6. Persisters store immutable events. `platform.App` implements
   `audit.Persister` using PostgreSQL (`audit_events` plus migration `0006`
   canonical columns) and `audit.MemoryPersister` provides a bounded local
   ledger for Personal edition/tests.

Historical audit rows are preserved: legacy flat columns remain and the
migration adds nullable/defaulted canonical columns without dropping data.

## Authorization and access modes

`internal/common/authorization` is the single authorization policy:

- `Evaluator.Evaluate` checks authentication, capability scopes, connection
  ACL levels, enabled state, operation classification, and write policy.
- Denials carry auditable `Decision` details (reason, code, configured access
  mode, requested capability, mutating flag, required ACL level).
- Unknown/unclassified operations are denied by default.
- Full connection ACL delegates management of that connection, matching the
  existing platform behavior.
- `platform.Authorizer` and `platform.Actor` are thin adapters over the common
  evaluator; `platform.ErrPolicy`/`ErrForbidden`/`ErrUnauthenticated` alias the
  common sentinels.

### Read-only / read-write

Querion's persisted connection policy is the boolean `allow_writes` (there is
no separate persisted `access_mode` field). `AccessMode` is derived from it:

- `allow_writes=false` → `read_only`
- `allow_writes=true` → `read_write`

Read operations (including POST-based OpenSearch `_search`) are permitted in
`read_only`. Mutations, administrative operations, and unclassified operations
are denied before provider access with `ErrPolicy`/`read_only_restriction`.
Provider-native permissions remain an additional security layer.

## Capabilities

`common/capabilities` owns static descriptors and dynamic feature evaluation.
OpenSearch registers descriptors such as `security`, `ism`, `transform`,
`alerting`, `anomaly_detection`, `ml`, `knn`, and `neural` with plugin hints;
discovery evaluates hints and deployment exclusions into a normalized
`capabilities.Discovery` (`features`, `feature_states`, metadata, timestamp).
Authorization scopes remain in `common/authorization` and are distinct from
discovered provider features.

## Configuration and dynamic UI schema

`common/config` provides provider-independent validation helpers, the
`IntegrationConfig` envelope, secret references, and recursive secret
redaction. Provider-specific typed settings and validation rules live inside
each integration package (`integrations/search/opensearch/config` for
OpenSearch). The legacy `internal/config.Profile` remains the persisted
compatibility envelope and delegates OpenSearch-specific normalization and
validation to the integration config package.

Every connection-capable integration publishes a declarative form schema in
`models.Integration` (`supports_connections`, `default_profile`, `sections`,
and `fields`). `models.FieldSchema` supports dot-path keys into the persisted
profile, field types (`text`, `number`, `checkbox`, `select`, `textarea`,
`secret`), select options, defaults, required/conditional visibility,
environment-reference secrets, clear-on-hide semantics, optional field groups,
and small transforms such as SSM parameter arrays.

The daemon exposes the full catalog at `GET /api/integrations` (alias
`GET /api/v1/integrations`). The response contains all registered integrations
with their metadata, capabilities, default profiles, sections, and field
schemas. The dashboard connection editor renders exclusively from this
catalog: adding or changing integration fields requires no frontend code
changes.';


## Errors

`common/errors` defines the standardized error categories (connection,
authentication, authorization, configuration, validation, unsupported,
execution, timeout, rate-limit, internal), error kinds, codes, HTTP mapping,
safe messages, error wrapping, and preserved causes. Provider errors are
translated into this model; `internal/apperrors` was removed and existing
imports point at the common package. OpenSearch's `Error` is a type alias for
the common error model.

## Connection lifecycle

`common/models.Connection` carries ID, name, integration type/category/
provider, status (`pending`, `active`, `disconnected`, `error`, `disabled`),
derived access mode, configuration reference, timestamps, and metadata.
`common/contracts` exposes connection creation, validation, health check,
capability discovery, and closure. Existing `db.Manager` retains pooling, lease
draining, tunnel watch/reconnect, and cleanup; SQL sessions expose common
metadata/health helpers, and the OpenSearch manager exposes common contract
adapters.

## Testing

Every change to `internal/common` should include unit tests for:

- contracts and provider defaults;
- registry registration, deterministic discovery, duplicate handling,
  config validation, and initialization;
- audit construction, validation, serialization, redaction, enrichment, and
  persistence separation;
- authorization evaluation, ACLs, access-mode enforcement, unknown-operation
  denial, and denial decisions;
- capability registration/evaluation and discovery normalization;
- configuration validation/redaction and error normalization.

Run `go test ./...`, `go vet ./...`, `gofmt`, and the frontend build after
changes.
