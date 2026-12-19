import type {
  FieldCondition,
  FieldSchema,
  FieldVisibility,
  FormSection,
  IntegrationDefinition,
  Profile,
} from "../types";

export interface SecretInput {
  envRef: string;
  raw: string;
}

export type SecretState = Record<string, SecretInput>;

type PlainObject = Record<string, unknown>;

export function isPlainObject(value: unknown): value is PlainObject {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

export function cloneProfile<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

export function getPath(source: unknown, path: string): unknown {
  if (!path) return undefined;
  let current: unknown = source;
  for (const part of path.split(".")) {
    if (!isPlainObject(current)) return undefined;
    if (!(part in current)) return undefined;
    current = current[part];
  }
  return current;
}

export function setPath(target: PlainObject, path: string, value: unknown): void {
  const parts = path.split(".").filter(Boolean);
  if (parts.length === 0) return;
  let current = target;
  for (let i = 0; i < parts.length - 1; i += 1) {
    const part = parts[i];
    const next = current[part];
    if (!isPlainObject(next)) {
      current[part] = {};
    }
    current = current[part] as PlainObject;
  }
  current[parts[parts.length - 1]] = value;
}

export function deletePath(target: PlainObject, path: string): void {
  const parts = path.split(".").filter(Boolean);
  if (parts.length === 0) return;
  const stack: Array<{ parent: PlainObject; key: string }> = [];
  let current: unknown = target;
  for (let i = 0; i < parts.length - 1; i += 1) {
    if (!isPlainObject(current)) return;
    const key = parts[i];
    stack.push({ parent: current, key });
    current = current[key];
  }
  if (!isPlainObject(current)) return;
  delete current[parts[parts.length - 1]];
  // Prune empty parent objects so optional groups (for example aws) disappear.
  for (let i = stack.length - 1; i >= 0; i -= 1) {
    const { parent, key } = stack[i];
    const value = parent[key];
    if (isPlainObject(value) && Object.keys(value).length === 0) {
      delete parent[key];
    } else {
      break;
    }
  }
}

export function deepMerge(base: unknown, override: unknown): unknown {
  if (isPlainObject(base) && isPlainObject(override)) {
    const out: PlainObject = { ...base };
    for (const [key, value] of Object.entries(override)) {
      if (value === undefined) continue;
      out[key] = key in out ? deepMerge(out[key], value) : cloneProfile(value);
    }
    return out;
  }
  return cloneProfile(override);
}

export function normalizeEnvRef(value: string): string {
  const trimmed = value.trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("${") && trimmed.endsWith("}")) return trimmed;
  return `\${${trimmed}}`;
}

function conditionEquals(actual: unknown, expected: unknown): boolean {
  if (actual === expected) return true;
  if (actual === undefined || actual === null) {
    return expected === "" || expected === null || expected === undefined;
  }
  if (typeof actual === "boolean") {
    return actual === (expected === true || expected === "true");
  }
  if (typeof actual === "number") {
    return actual === Number(expected);
  }
  return String(actual) === String(expected);
}

function conditionMatches(profile: unknown, condition: FieldCondition): boolean {
  const actual = getPath(profile, condition.field);
  const expected = condition.value;
  switch (condition.operator) {
    case "equals":
      return conditionEquals(actual, expected);
    case "not_equals":
      return !conditionEquals(actual, expected);
    case "in": {
      const list = Array.isArray(expected) ? expected : [expected];
      return list.some((item) => conditionEquals(actual, item));
    }
    case "not_in": {
      const list = Array.isArray(expected) ? expected : [expected];
      return !list.some((item) => conditionEquals(actual, item));
    }
    case "truthy":
      return Boolean(actual);
    case "exists":
      return actual !== undefined && actual !== null && actual !== "";
    default:
      return false;
  }
}

export function matchesVisibility(
  profile: unknown,
  visibility: FieldVisibility | undefined | null,
): boolean {
  if (!visibility) return true;
  if (visibility.all && visibility.all.length > 0) {
    if (!visibility.all.every((condition) => conditionMatches(profile, condition))) {
      return false;
    }
  }
  if (visibility.any && visibility.any.length > 0) {
    if (!visibility.any.some((condition) => conditionMatches(profile, condition))) {
      return false;
    }
  }
  return true;
}

export function sectionForField(
  sections: FormSection[] | undefined,
  field: FieldSchema,
): FormSection | undefined {
  if (!sections) return undefined;
  return sections.find((section) => section.id === field.section);
}

export function isGroupEnabled(
  section: FormSection | undefined,
  groups: Record<string, boolean>,
): boolean {
  if (!section?.optional_group) return true;
  return groups[section.optional_group] !== false;
}

export function isFieldVisible(
  profile: unknown,
  field: FieldSchema,
  sections: FormSection[] | undefined,
  groups: Record<string, boolean>,
): boolean {
  const section = sectionForField(sections, field);
  if (!isGroupEnabled(section, groups)) return false;
  return matchesVisibility(profile, field.visible_when);
}

export function isFieldRequired(profile: unknown, field: FieldSchema): boolean {
  if (field.required) return true;
  if (!field.required_when) return false;
  return matchesVisibility(profile, field.required_when);
}

export function initialGroupStates(
  profile: unknown,
  integration: IntegrationDefinition,
): Record<string, boolean> {
  const groups: Record<string, boolean> = {};
  for (const section of integration.sections ?? []) {
    if (!section.optional_group) continue;
    const checkPath = section.optional_check || section.optional_group;
    const value = getPath(profile, checkPath);
    groups[section.optional_group] = value !== undefined && value !== null;
  }
  return groups;
}

export function initialSecretState(
  profile: unknown,
  integration: IntegrationDefinition,
): SecretState {
  const state: SecretState = {};
  for (const field of integration.fields ?? []) {
    if (!field.secret) continue;
    const rawValue = getPath(profile, field.key);
    const value = typeof rawValue === "string" ? rawValue : "";
    if (field.env_ref && value.startsWith("${")) {
      state[field.key] = { envRef: value, raw: "" };
    } else {
      state[field.key] = { envRef: "", raw: value };
    }
  }
  return state;
}

export function mergeProfileWithDefaults(
  integration: IntegrationDefinition,
  existing?: Profile,
): Profile {
  const base = cloneProfile(
    (integration.default_profile ?? {}) as PlainObject,
  );
  if (!existing) {
    setPath(base, "connection.engine", integration.id);
    return base as unknown as Profile;
  }
  const merged = deepMerge(base, existing as unknown as PlainObject) as PlainObject;
  const connection = merged.connection;
  if (isPlainObject(connection) && !connection.engine) {
    connection.engine = integration.id;
  }
  return merged as unknown as Profile;
}

export function displayValue(profile: unknown, field: FieldSchema): string | number {
  let value = getPath(profile, field.key);
  if (value === undefined || value === null) {
    value = field.default;
  }
  if (value === undefined || value === null) return "";
  if (field.transform === "ssm_param" && Array.isArray(value)) {
    return value.length > 0 ? String(value[0] ?? "") : "";
  }
  if (field.type === "checkbox") return Boolean(value) ? "true" : "false";
  if (field.type === "select" && field.value_type === "boolean") {
    return Boolean(value) || value === "true" ? "true" : "false";
  }
  if (field.type === "number") {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : "";
  }
  if (typeof value === "object") return JSON.stringify(value);
  return String(value);
}

export function inputValueForField(
  field: FieldSchema,
  raw: string | number | boolean,
): unknown {
  if (field.type === "checkbox") return Boolean(raw);
  if (field.type === "number") {
    if (raw === "") return 0;
    const parsed = Number(raw);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  if (field.type === "select" && field.value_type === "boolean") {
    return raw === true || raw === "true";
  }
  return raw;
}

function transformForProfile(field: FieldSchema, value: unknown): unknown {
  if (field.transform === "ssm_param") {
    if (Array.isArray(value)) return value;
    if (value === undefined || value === null) return undefined;
    const text = String(value).trim();
    return text ? [text] : undefined;
  }
  return value;
}

export function buildProfileFromSchema(
  profile: Profile,
  integration: IntegrationDefinition,
  secrets: SecretState,
  groups: Record<string, boolean>,
): Profile {
  const base = profile as unknown as PlainObject;
  const next = cloneProfile(profile) as unknown as PlainObject;
  next.connection = isPlainObject(next.connection) ? next.connection : {};
  setPath(next, "connection.engine", integration.id);
  const sections = integration.sections;

  for (const section of sections ?? []) {
    if (section.optional_group && !isGroupEnabled(section, groups)) {
      deletePath(next, section.optional_group);
    }
  }

  for (const field of integration.fields ?? []) {
    const visible = isFieldVisible(base, field, sections, groups);
    if (!visible) {
      if (field.clear_when_hidden) deletePath(next, field.key);
      continue;
    }
    if (field.secret) {
      const secret = secrets[field.key] ?? { envRef: "", raw: "" };
      let value = "";
      if (field.env_ref) {
        if (secret.raw !== "") value = secret.raw;
        else if (secret.envRef.trim() !== "") value = normalizeEnvRef(secret.envRef);
        else {
          const current = getPath(base, field.key);
          value = typeof current === "string" ? current : "";
        }
      } else {
        if (secret.raw !== "") value = secret.raw;
        else {
          const current = getPath(base, field.key);
          value = typeof current === "string" ? current : "";
        }
      }
      setPath(next, field.key, value);
      continue;
    }

    let raw = getPath(base, field.key);
    if (raw === undefined || raw === null) raw = field.default;
    if (raw === undefined || raw === null) continue;

    let value: unknown;
    if (field.type === "checkbox") {
      value = Boolean(raw);
    } else if (field.type === "number") {
      const parsed = Number(raw);
      value = Number.isFinite(parsed) ? parsed : 0;
    } else if (field.type === "select" && field.value_type === "boolean") {
      value = raw === true || raw === "true";
    } else if (field.type === "text" || field.type === "textarea") {
      value = typeof raw === "string" ? raw.trim() : String(raw);
    } else if (field.type === "select") {
      value = String(raw);
    } else {
      value = raw;
    }
    const transformed = transformForProfile(field, value);
    if (transformed === undefined) {
      deletePath(next, field.key);
    } else {
      setPath(next, field.key, transformed);
    }
  }
  return next as unknown as Profile;
}

export function validateProfileFromSchema(
  profile: Profile,
  integration: IntegrationDefinition,
  groups: Record<string, boolean>,
  hasStoredSecret: boolean,
): string | null {
  const sections = integration.sections;
  for (const field of integration.fields ?? []) {
    const visible = isFieldVisible(profile, field, sections, groups);
    if (!visible) continue;
    if (!isFieldRequired(profile, field)) continue;
    const value = getPath(profile, field.key);
    let empty = value === undefined || value === null || value === "";
    if (field.transform === "ssm_param" && Array.isArray(value)) {
      empty = value.length === 0 || !String(value[0] ?? "").trim();
    }
    if (
      empty &&
      field.secret &&
      hasStoredSecret &&
      (field.key === "credentials.password" || field.key === "credentials.api_key")
    ) {
      empty = false;
    }
    if (empty) {
      return `${field.label} is required.`;
    }
  }
  return null;
}
