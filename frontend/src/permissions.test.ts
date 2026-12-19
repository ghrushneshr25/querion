import assert from "node:assert/strict";
import test from "node:test";
import {
  canCapability,
  canEditConnection,
  resolveAccessLevel,
} from "./permissions.ts";
import type { SessionResponse } from "./types.ts";

const baseSession: SessionResponse = {
  actor: { type: "user", username: "alice", roles: ["read_only"] },
  capabilities: ["connection.read", "connection.execute_read"],
  authenticated: true,
  roles: ["read_only"],
  connection_access: { c1: "read", c2: "full" },
};

test("admin sessions have full access and edit rights", () => {
  const admin: SessionResponse = {
    ...baseSession,
    capabilities: ["connection.read", "connection.manage", "connection.execute_read"],
    roles: ["admin"],
    actor: { ...baseSession.actor, roles: ["admin"] },
  };
  assert.equal(resolveAccessLevel(admin, {}, "unknown"), "full");
  assert.equal(canCapability(admin, {}, "connection.manage"), true);
  assert.equal(canEditConnection(admin, {}, "unknown"), true);
});

test("connection.read without manage cannot create or edit", () => {
  assert.equal(canCapability(baseSession, {}, "connection.read", "c1"), true);
  assert.equal(canCapability(baseSession, {}, "connection.manage"), false);
  assert.equal(canEditConnection(baseSession, {}, "c1"), false);
  assert.equal(canEditConnection(baseSession, {}, "c2"), true);
});

test("execute_write requires write or full access", () => {
  const writer: SessionResponse = {
    ...baseSession,
    capabilities: ["connection.read", "connection.execute_write"],
  };
  assert.equal(canCapability(writer, {}, "connection.execute_write", "c1"), false);
  assert.equal(canCapability(writer, {}, "connection.execute_write", "c2"), true);
  assert.equal(
    canCapability(writer, { c1: "write" }, "connection.execute_write", "c1"),
    true,
  );
});

test("missing connection access is denied by default", () => {
  assert.equal(resolveAccessLevel(baseSession, {}, "missing"), "none");
  assert.equal(canCapability(baseSession, {}, "connection.read", "missing"), false);
});

test("OpenSearch capabilities honor connection ACL levels and full delegation", () => {
  const reader: SessionResponse = {
    ...baseSession,
    capabilities: [
      "connection.read",
      "opensearch.connection.view",
      "opensearch.search.execute",
      "opensearch.document.write",
      "opensearch.connection.manage",
    ],
    connection_access: { c1: "read", c2: "full", c3: "write" },
  };
  assert.equal(canCapability(reader, {}, "opensearch.search.execute", "c1"), true);
  assert.equal(canCapability(reader, {}, "opensearch.document.write", "c1"), false);
  assert.equal(canCapability(reader, {}, "opensearch.document.write", "c3"), true);
  assert.equal(canCapability(reader, {}, "opensearch.document.write", "c2"), true);
  assert.equal(canCapability(reader, {}, "opensearch.connection.manage", "c3"), false);
  assert.equal(canCapability(reader, {}, "opensearch.connection.manage", "c2"), true);

  const fullAclOnly: SessionResponse = {
    ...baseSession,
    capabilities: [],
    connection_access: { c2: "full" },
  };
  assert.equal(canCapability(fullAclOnly, {}, "opensearch.connection.manage", "c2"), true);
  assert.equal(canCapability(fullAclOnly, {}, "opensearch.connection.manage", "c1"), false);
});
