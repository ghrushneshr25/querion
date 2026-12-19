import assert from "node:assert/strict";
import test from "node:test";
import {
  buildProfileFromSchema,
  deepMerge,
  deletePath,
  getPath,
  initialGroupStates,
  initialSecretState,
  matchesVisibility,
  mergeProfileWithDefaults,
  normalizeEnvRef,
  setPath,
  validateProfileFromSchema,
} from "./components/connectionSchema.ts";
import type { IntegrationDefinition, Profile } from "./types.ts";

const openSearchIntegration: IntegrationDefinition = {
  id: "opensearch",
  name: "OpenSearch",
  category: "search",
  provider: "opensearch",
  supports_connections: true,
  default_profile: {
    name: "",
    connection: {
      engine: "opensearch",
      endpoint: "https://localhost:9200",
      deployment_type: "self_managed",
      auth_type: "none",
      request_timeout_seconds: 30,
    },
    credentials: { provider: "inline", password: "", api_key: "" },
    allow_writes: false,
  },
  sections: [
    { id: "connection", title: "Connection" },
    { id: "authentication", title: "Authentication" },
    { id: "transport", title: "SSM tunnel", optional_group: "aws", optional_check: "aws.ssm_tunnel" },
  ],
  fields: [
    { key: "name", label: "Name", type: "text", section: "connection", required: true },
    { key: "connection.endpoint", label: "Endpoint", type: "text", section: "connection", required: true },
    { key: "connection.auth_type", label: "Auth", type: "select", section: "authentication" },
    {
      key: "credentials.password",
      label: "Password",
      type: "secret",
      secret: true,
      env_ref: true,
      section: "authentication",
      visible_when: { all: [{ field: "connection.auth_type", operator: "equals", value: "basic" }] },
      required_when: { all: [{ field: "connection.auth_type", operator: "equals", value: "basic" }] },
      clear_when_hidden: true,
    },
    {
      key: "credentials.api_key",
      label: "API key",
      type: "secret",
      secret: true,
      env_ref: true,
      section: "authentication",
      visible_when: { all: [{ field: "connection.auth_type", operator: "equals", value: "api_key" }] },
      clear_when_hidden: true,
    },
    { key: "allow_writes", label: "Access", type: "select", section: "access", value_type: "boolean", options: [{ value: "false", label: "Read Only" }, { value: "true", label: "Read & Write" }] },
    { key: "aws.profile", label: "AWS profile", type: "text", section: "transport" },
    { key: "aws.ssm_tunnel.target", label: "Target", type: "text", section: "transport", required: true },
    { key: "aws.ssm_tunnel.parameters.host", label: "Remote host", type: "text", section: "transport", transform: "ssm_param", required: true },
    { key: "aws.ssm_tunnel.parameters.portNumber", label: "Remote port", type: "text", section: "transport", transform: "ssm_param", default: "5432" },
  ],
};

test("path helpers mutate and prune safely", () => {
  const target: Record<string, unknown> = { name: "x" };
  setPath(target, "connection.endpoint", "https://localhost:9200");
  setPath(target, "aws.ssm_tunnel.target", "i-1");
  assert.equal(getPath(target, "connection.endpoint"), "https://localhost:9200");
  deletePath(target, "aws.ssm_tunnel.target");
  assert.equal(target.aws, undefined);
  setPath(target, "aws.ssm_tunnel.target", "i-2");
  setPath(target, "aws.profile", "dev");
  assert.equal(getPath(target, "aws.profile"), "dev");
});

test("visibility conditions support equals, not_equals, in, and any", () => {
  const profile = { connection: { auth_type: "basic", deployment_type: "self_managed" } };
  assert.equal(matchesVisibility(profile, { all: [{ field: "connection.auth_type", operator: "equals", value: "basic" }] }), true);
  assert.equal(matchesVisibility(profile, { all: [{ field: "connection.auth_type", operator: "not_equals", value: "none" }] }), true);
  assert.equal(matchesVisibility(profile, { all: [{ field: "connection.auth_type", operator: "in", value: ["none", "api_key"] }] }), false);
  assert.equal(
    matchesVisibility(profile, {
      any: [
        { field: "connection.auth_type", operator: "equals", value: "aws_sigv4" },
        { field: "connection.deployment_type", operator: "in", value: ["aws_service"] },
      ],
    }),
    false,
  );
  assert.equal(normalizeEnvRef("OPENSEARCH_PASSWORD"), "${OPENSEARCH_PASSWORD}");
  assert.equal(normalizeEnvRef("${OPENSEARCH_PASSWORD}"), "${OPENSEARCH_PASSWORD}");
});

test("mergeProfileWithDefaults preserves existing and adds missing defaults", () => {
  const existing = {
    id: "c1",
    name: "logs",
    connection: { endpoint: "https://search.example", auth_type: "basic" },
    credentials: { provider: "inline", password: "" },
    allow_writes: true,
  } as unknown as Profile;
  const merged = mergeProfileWithDefaults(openSearchIntegration, existing);
  assert.equal(merged.id, "c1");
  assert.equal(merged.name, "logs");
  assert.equal(merged.connection.endpoint, "https://search.example");
  assert.equal(merged.connection.deployment_type, "self_managed");
  assert.equal(merged.connection.auth_type, "basic");
  assert.equal(merged.allow_writes, true);
  assert.equal((deepMerge({ a: { b: 1, c: 2 } }, { a: { b: 3 } }) as { a: Record<string, number> }).a.b, 3);
});

test("buildProfileFromSchema applies secrets, env refs, visibility, transforms, and optional groups", () => {
  const base = mergeProfileWithDefaults(openSearchIntegration);
  setPath(base as unknown as Record<string, unknown>, "name", "logs");
  setPath(base as unknown as Record<string, unknown>, "connection.auth_type", "basic");
  setPath(base as unknown as Record<string, unknown>, "connection.user", "alice");
  const secrets = initialSecretState(base, openSearchIntegration);
  secrets["credentials.password"] = { envRef: "OPENSEARCH_PASSWORD", raw: "" };
  const built = buildProfileFromSchema(base, openSearchIntegration, secrets, {
    aws: false,
  });
  assert.equal(built.connection.auth_type, "basic");
  assert.equal(built.credentials.password, "${OPENSEARCH_PASSWORD}");
  assert.equal(built.credentials.api_key, undefined);

  // API key mode clears hidden password and uses raw API key.
  const keyBase = mergeProfileWithDefaults(openSearchIntegration);
  setPath(keyBase as unknown as Record<string, unknown>, "name", "logs");
  setPath(keyBase as unknown as Record<string, unknown>, "connection.auth_type", "api_key");
  const keySecrets = initialSecretState(keyBase, openSearchIntegration);
  keySecrets["credentials.api_key"] = { envRef: "", raw: "raw-key" };
  const keyBuilt = buildProfileFromSchema(keyBase, openSearchIntegration, keySecrets, {});
  assert.equal(keyBuilt.credentials.api_key, "raw-key");
  assert.equal(keyBuilt.credentials.password, undefined);

  // Optional SSM group: disabled removes aws; enabled creates nested params.
  const tunnelBase = mergeProfileWithDefaults(openSearchIntegration);
  const root = tunnelBase as unknown as Record<string, unknown>;
  setPath(root, "aws.profile", "dev");
  setPath(root, "aws.ssm_tunnel.target", "i-1");
  setPath(root, "aws.ssm_tunnel.parameters.host", "db.internal");
  const disabled = buildProfileFromSchema(tunnelBase, openSearchIntegration, {}, { aws: false });
  assert.equal((disabled as unknown as Record<string, unknown>).aws, undefined);
  const enabled = buildProfileFromSchema(tunnelBase, openSearchIntegration, {}, { aws: true });
  assert.deepEqual(enabled.aws?.ssm_tunnel?.parameters?.host, ["db.internal"]);
  assert.deepEqual(enabled.aws?.ssm_tunnel?.parameters?.portNumber, ["5432"]);
  assert.equal(initialGroupStates(tunnelBase, openSearchIntegration).aws, true);
});

test("validateProfileFromSchema enforces visible required fields and stored secrets", () => {
  const base = mergeProfileWithDefaults(openSearchIntegration);
  const root = base as unknown as Record<string, unknown>;
  setPath(root, "name", "logs");
  setPath(root, "connection.auth_type", "basic");
  const groups = { aws: false };
  assert.equal(
    validateProfileFromSchema(base, openSearchIntegration, groups, false),
    "Password is required.",
  );
  assert.equal(
    validateProfileFromSchema(base, openSearchIntegration, groups, true),
    null,
  );
  setPath(root, "connection.auth_type", "none");
  assert.equal(
    validateProfileFromSchema(base, openSearchIntegration, groups, false),
    null,
  );
  // Optional group disabled skips its required fields.
  assert.equal(
    validateProfileFromSchema(base, openSearchIntegration, groups, false),
    null,
  );
  const tunnelBase = mergeProfileWithDefaults(openSearchIntegration);
  setPath(tunnelBase as unknown as Record<string, unknown>, "name", "logs");
  const tunnelRequired = buildProfileFromSchema(
    tunnelBase,
    openSearchIntegration,
    {},
    { aws: true },
  );
  assert.equal(
    validateProfileFromSchema(tunnelRequired, openSearchIntegration, { aws: true }, false),
    "Target is required.",
  );
});
