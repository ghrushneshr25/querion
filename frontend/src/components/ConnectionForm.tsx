import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { useNavigate } from "react-router-dom";
import { APIError, errorMessage, getIntegrations, listAWSProfiles } from "../api";
import { useAuth } from "../auth/AuthContext";
import { useApp } from "../context";
import type {
  FieldSchema,
  FormSection,
  IntegrationDefinition,
  Profile,
  ProfileEntry,
} from "../types";
import {
  buildProfileFromSchema,
  cloneProfile,
  displayValue,
  initialGroupStates,
  initialSecretState,
  inputValueForField,
  isFieldRequired,
  isFieldVisible,
  mergeProfileWithDefaults,
  setPath,
  validateProfileFromSchema,
  type SecretState,
} from "./connectionSchema";

function TextField({
  label,
  value,
  onChange,
  type = "text",
  placeholder,
  help,
  required,
}: {
  label: string;
  value: string | number;
  onChange: (value: string) => void;
  type?: string;
  placeholder?: string;
  help?: string;
  required?: boolean;
}) {
  return (
    <label className="field">
      <span>
        {label}
        {required ? <em> *</em> : null}
      </span>
      <input
        type={type}
        value={value}
        placeholder={placeholder}
        onChange={(event) => onChange(event.target.value)}
      />
      {help ? <small>{help}</small> : null}
    </label>
  );
}

function TextAreaField({
  label,
  value,
  onChange,
  placeholder,
  help,
  required,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  help?: string;
  required?: boolean;
}) {
  return (
    <label className="field">
      <span>
        {label}
        {required ? <em> *</em> : null}
      </span>
      <textarea
        className="os-textarea"
        rows={4}
        value={value}
        placeholder={placeholder}
        onChange={(event) => onChange(event.target.value)}
      />
      {help ? <small>{help}</small> : null}
    </label>
  );
}

function SelectField({
  label,
  value,
  onChange,
  help,
  required,
  children,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  help?: string;
  required?: boolean;
  children: ReactNode;
}) {
  return (
    <label className="field">
      <span>
        {label}
        {required ? <em> *</em> : null}
      </span>
      <select value={value} onChange={(event) => onChange(event.target.value)}>
        {children}
      </select>
      {help ? <small>{help}</small> : null}
    </label>
  );
}

function CheckboxField({
  label,
  checked,
  onChange,
  help,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  help?: string;
}) {
  return (
    <label className="check-field">
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.target.checked)}
      />
      <span>
        {label}
        {help ? <small>{help}</small> : null}
      </span>
    </label>
  );
}

function isAWSProfileField(field: FieldSchema): boolean {
  return field.key === "credentials.profile" || field.key === "aws.profile";
}

function DynamicField({
  field,
  profile,
  secrets,
  hasStoredSecret,
  awsProfileOptions,
  onValueChange,
  onSecretChange,
}: {
  field: FieldSchema;
  profile: Profile;
  secrets: SecretState;
  hasStoredSecret: boolean;
  awsProfileOptions: string[] | null;
  onValueChange: (field: FieldSchema, value: unknown) => void;
  onSecretChange: (key: string, patch: { envRef?: string; raw?: string }) => void;
}) {
  const required = isFieldRequired(profile, field);
  if (field.secret) {
    const secret = secrets[field.key] ?? { envRef: "", raw: "" };
    const rawPlaceholder = hasStoredSecret
      ? "Stored secret — leave blank to keep"
      : field.placeholder || "Leave blank to keep an existing secret";
    if (field.env_ref) {
      return (
        <>
          <TextField
            label="Environment reference"
            value={secret.envRef}
            onChange={(value) => onSecretChange(field.key, { envRef: value })}
            placeholder={field.env_placeholder || "ENV_VAR or ${ENV_VAR}"}
            help={field.help || "Preferred over storing a raw secret."}
          />
          <TextField
            label={field.label}
            type="password"
            value={secret.raw}
            onChange={(value) => onSecretChange(field.key, { raw: value })}
            placeholder={rawPlaceholder}
            required={required}
          />
        </>
      );
    }
    return (
      <TextField
        label={field.label}
        type="password"
        value={secret.raw}
        onChange={(value) => onSecretChange(field.key, { raw: value })}
        placeholder={rawPlaceholder}
        help={field.help}
        required={required}
      />
    );
  }

  const value = displayValue(profile, field);
  if (isAWSProfileField(field) && awsProfileOptions) {
    const current = String(value);
    const known = awsProfileOptions.includes(current);
    const help = awsProfileOptions.length === 0
      ? [field.help, "No AWS profiles found in ~/.aws. Add one on the AWS Profiles page."]
          .filter(Boolean)
          .join(" ")
      : field.help;
    return (
      <SelectField
        label={field.label}
        value={current}
        help={help}
        required={required}
        onChange={(next) => onValueChange(field, next)}
      >
        <option value="">
          {required
            ? "Select an AWS profile…"
            : "Default AWS credential chain (none)"}
        </option>
        {awsProfileOptions.map((name) => (
          <option key={name} value={name}>
            {name}
          </option>
        ))}
        {current && !known ? (
          <option value={current}>{current} (not found in ~/.aws)</option>
        ) : null}
      </SelectField>
    );
  }
  switch (field.type) {
    case "number":
      return (
        <TextField
          label={field.label}
          type="number"
          value={value}
          placeholder={field.placeholder}
          help={field.help}
          required={required}
          onChange={(next) =>
            onValueChange(field, inputValueForField(field, next))
          }
        />
      );
    case "select":
      return (
        <SelectField
          label={field.label}
          value={String(value)}
          help={field.help}
          required={required}
          onChange={(next) =>
            onValueChange(field, inputValueForField(field, next))
          }
        >
          {(field.options ?? []).map((option) => (
            <option key={option.value} value={option.value}>
              {option.label}
            </option>
          ))}
        </SelectField>
      );
    case "textarea":
      return (
        <TextAreaField
          label={field.label}
          value={String(value)}
          placeholder={field.placeholder}
          help={field.help}
          required={required}
          onChange={(next) => onValueChange(field, next)}
        />
      );
    default:
      return (
        <TextField
          label={field.label}
          value={String(value)}
          placeholder={field.placeholder}
          help={field.help}
          required={required}
          onChange={(next) => onValueChange(field, next)}
        />
      );
  }
}

export default function ConnectionForm({
  existing,
  cloneFrom,
}: {
  existing?: ProfileEntry;
  cloneFrom?: ProfileEntry;
}) {
  const { save, testDraft, notify, state } = useApp();
  const { isPersonal } = useAuth();
  const navigate = useNavigate();
  const activeRef = useRef(true);
  const existingRef = useRef(existing);
  const cloneRef = useRef(cloneFrom);
  cloneRef.current = cloneFrom;
  const baselineRevision = useRef(state?.store.revision ?? "");
  const [catalog, setCatalog] = useState<IntegrationDefinition[]>([]);
  const [awsProfileNames, setAwsProfileNames] = useState<string[]>([]);
  const [integrationId, setIntegrationId] = useState("");
  const [profile, setProfile] = useState<Profile | null>(null);
  const [secrets, setSecrets] = useState<SecretState>({});
  const [groups, setGroups] = useState<Record<string, boolean>>({});
  const [schemaLoading, setSchemaLoading] = useState(true);
  const [schemaError, setSchemaError] = useState("");
  const [testBeforeSave, setTestBeforeSave] = useState(true);
  const [busy, setBusy] = useState<"test" | "save" | null>(null);
  const [message, setMessage] = useState<{
    kind: "ok" | "error" | "info";
    text: string;
  } | null>(null);

  useEffect(() => {
    activeRef.current = true;
    return () => {
      activeRef.current = false;
    };
  }, []);
  useEffect(() => {
    if (!baselineRevision.current && state?.store.revision) {
      baselineRevision.current = state.store.revision;
    }
  }, [state]);

  const loadSchemas = useCallback(async () => {
    setSchemaLoading(true);
    setSchemaError("");
    try {
      const response = await getIntegrations();
      const candidates = (response.integrations ?? []).filter(
        (item) =>
          item.supports_connections !== false && (item.fields?.length ?? 0) > 0,
      );
      if (candidates.length === 0) {
        throw new Error("No connection integrations are registered on this daemon.");
      }
      const entry = existingRef.current ?? cloneRef.current;
      const existingEngine = (entry?.profile.connection.engine || "postgres").toLowerCase();
      const selected =
        candidates.find((item) => item.id === existingEngine) ??
        candidates.find((item) => item.id === "postgres") ??
        candidates[0];
      let initialProfile = mergeProfileWithDefaults(selected, entry?.profile);
      if (!existingRef.current && cloneRef.current) {
        const root = initialProfile as unknown as Record<string, unknown>;
        delete root.id;
        setPath(root, "name", `${cloneRef.current.profile.name}-copy`);
        initialProfile = root as unknown as Profile;
      }
      setCatalog(candidates);
      setIntegrationId(selected.id);
      setProfile(initialProfile);
      setSecrets(initialSecretState(initialProfile, selected));
      setGroups(initialGroupStates(initialProfile, selected));
    } catch (err) {
      setSchemaError(
        errorMessage(err, "Could not load integration field definitions."),
      );
    } finally {
      setSchemaLoading(false);
    }
  }, []);

  const loadAWSProfiles = useCallback(async () => {
    if (!isPersonal) {
      setAwsProfileNames([]);
      return;
    }
    try {
      const profiles = await listAWSProfiles();
      setAwsProfileNames(profiles.map((profile) => profile.name).sort());
    } catch {
      setAwsProfileNames([]);
    }
  }, [isPersonal]);

  useEffect(() => {
    void loadSchemas();
  }, [loadSchemas]);

  useEffect(() => {
    void loadAWSProfiles();
  }, [loadAWSProfiles]);

  const integration = catalog.find((item) => item.id === integrationId);
  const sourceEntry = existingRef.current ?? cloneRef.current;
  const hasStoredSecret = Boolean(sourceEntry?.has_inline_secret);
  const cloneSourceID = existingRef.current ? undefined : cloneRef.current?.profile.id;

  function changeIntegration(nextId: string) {
    const next = catalog.find((item) => item.id === nextId);
    if (!next) return;
    const currentName = profile?.name ?? "";
    const nextProfile = mergeProfileWithDefaults(next);
    const root = nextProfile as unknown as Record<string, unknown>;
    setPath(root, "name", currentName);
    if (existingRef.current?.profile.id) {
      setPath(root, "id", existingRef.current.profile.id);
    }
    setIntegrationId(next.id);
    setProfile(nextProfile);
    setSecrets(initialSecretState(nextProfile, next));
    setGroups(initialGroupStates(nextProfile, next));
    setMessage(null);
  }

  function updateField(field: FieldSchema, value: unknown) {
    setProfile((current) => {
      if (!current) return current;
      const next = cloneProfile(current);
      setPath(next as unknown as Record<string, unknown>, field.key, value);
      return next;
    });
  }

  function updateSecret(key: string, patch: { envRef?: string; raw?: string }) {
    setSecrets((current) => ({
      ...current,
      [key]: {
        ...(current[key] ?? { envRef: "", raw: "" }),
        ...patch,
      },
    }));
  }

  function updateGroup(group: string, checked: boolean) {
    setGroups((current) => ({ ...current, [group]: checked }));
  }

  function candidateProfile(): Profile | null {
    if (!profile || !integration) return null;
    return buildProfileFromSchema(profile, integration, secrets, groups);
  }

  async function onTest() {
    const candidate = candidateProfile();
    if (!candidate || !integration) return;
    const problem = validateProfileFromSchema(
      candidate,
      integration,
      groups,
      hasStoredSecret,
    );
    if (problem) {
      setMessage({ kind: "error", text: problem });
      return;
    }
    setBusy("test");
    setMessage({ kind: "info", text: "Testing connection through the daemon…" });
    try {
      const result = await testDraft(candidate, cloneSourceID);
      if (!activeRef.current) return;
      if (result.ok) {
        setMessage({
          kind: "ok",
          text: `Connection passed in ${result.latency_ms}ms.`,
        });
        notify(`Connection passed in ${result.latency_ms}ms.`, "ok");
      } else {
        setMessage({ kind: "error", text: result.error || "Connection test failed." });
      }
    } catch (err) {
      if (!activeRef.current) return;
      setMessage({
        kind: "error",
        text: errorMessage(err, "Connection test failed."),
      });
    } finally {
      if (activeRef.current) setBusy(null);
    }
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    const candidate = candidateProfile();
    if (!candidate || !integration) return;
    const problem = validateProfileFromSchema(
      candidate,
      integration,
      groups,
      hasStoredSecret,
    );
    if (problem) {
      setMessage({ kind: "error", text: problem });
      return;
    }

    setBusy("save");
    setMessage(null);
    try {
      if (testBeforeSave) {
        setMessage({ kind: "info", text: "Testing before save…" });
        const result = await testDraft(candidate, cloneSourceID);
        if (!activeRef.current) return;
        if (!result.ok) {
          setMessage({
            kind: "error",
            text: result.error || "Connection test failed.",
          });
          return;
        }
      }
      if (!activeRef.current) return;
      await save(
        candidate,
        existingRef.current?.profile.id,
        baselineRevision.current || undefined,
        cloneSourceID,
      );
      if (!activeRef.current) return;
      if (existingRef.current?.profile.id) {
        navigate(`/connections/${existingRef.current.profile.id}`);
      } else {
        navigate("/connections");
      }
    } catch (err) {
      if (!activeRef.current) return;
      if (err instanceof APIError && err.status === 409) {
        setMessage({
          kind: "error",
          text: "The store changed while you were editing. Refresh and try again.",
        });
      } else {
        setMessage({
          kind: "error",
          text: errorMessage(err, "Save failed."),
        });
      }
    } finally {
      if (activeRef.current) setBusy(null);
    }
  }

  if (schemaLoading) {
    return (
      <div className="editor">
        <div className="form-message info" role="status">
          Loading connection fields from the daemon…
        </div>
      </div>
    );
  }

  if (schemaError || !profile || !integration) {
    return (
      <div className="editor">
        <div className="form-message error" role="alert">
          {schemaError || "Connection field definitions are unavailable."}
        </div>
        <div className="row-actions">
          <button
            className="button"
            type="button"
            onClick={() => {
              void loadSchemas();
              void loadAWSProfiles();
            }}
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  const sections: FormSection[] =
    integration.sections && integration.sections.length > 0
      ? integration.sections
      : [{ id: "connection", title: "Connection" }];
  const fields = integration.fields ?? [];

  return (
    <form className="editor" noValidate onSubmit={(event) => void onSubmit(event)}>
      <div className="editor-head">
        <div>
          <h2>
            {existing
              ? `Edit ${existing.profile.name}`
              : cloneFrom
                ? `Clone ${cloneFrom.profile.name}`
                : "New connection"}
          </h2>
          <p>
            Fields are provided by the daemon integration catalog. The daemon
            validates the draft before the store is changed. Writes remain
            disabled unless explicitly allowed.
          </p>
        </div>
      </div>

      {sections.map((section, index) => {
        const sectionFields = fields.filter((field) => field.section === section.id);
        if (sectionFields.length === 0 && !section.optional_group) return null;
        const groupEnabled = section.optional_group
          ? groups[section.optional_group] !== false
          : true;
        const visibleFields = sectionFields.filter(
          (field) =>
            field.type !== "checkbox" &&
            isFieldVisible(profile, field, sections, groups),
        );
        const visibleChecks = sectionFields.filter(
          (field) =>
            field.type === "checkbox" &&
            isFieldVisible(profile, field, sections, groups),
        );
        if (groupEnabled && visibleFields.length === 0 && visibleChecks.length === 0) {
          return null;
        }
        return (
          <section className="form-section" key={section.id}>
            <h3>{section.title}</h3>
            {section.description ? (
              <p className="panel-sub">{section.description}</p>
            ) : null}
            {section.optional_group ? (
              <CheckboxField
                label={section.toggle_label || `Enable ${section.title}`}
                checked={groupEnabled}
                onChange={(checked) =>
                  updateGroup(section.optional_group as string, checked)
                }
                help={section.toggle_help}
              />
            ) : null}
            {groupEnabled ? (
              <>
                {visibleFields.length > 0 || index === 0 ? (
                  <div className="form-grid" style={section.optional_group ? { marginTop: 14 } : undefined}>
                    {index === 0 ? (
                      <SelectField
                        label="Integration"
                        value={integrationId}
                        help={integration.description}
                        onChange={changeIntegration}
                      >
                        {catalog.map((item) => (
                          <option key={item.id} value={item.id}>
                            {item.name}
                          </option>
                        ))}
                      </SelectField>
                    ) : null}
                    {visibleFields.map((field) => (
                      <DynamicField
                        key={field.key}
                        field={field}
                        profile={profile}
                        secrets={secrets}
                        hasStoredSecret={hasStoredSecret}
                        awsProfileOptions={isPersonal ? awsProfileNames : null}
                        onValueChange={updateField}
                        onSecretChange={updateSecret}
                      />
                    ))}
                  </div>
                ) : null}
                {visibleChecks.length > 0 ? (
                  <div className="dynamic-form-checks">
                    {visibleChecks.map((field) => (
                      <CheckboxField
                        key={field.key}
                        label={field.label}
                        checked={Boolean(
                          displayValue(profile, field) === "true",
                        )}
                        onChange={(checked) => updateField(field, checked)}
                        help={field.help}
                      />
                    ))}
                  </div>
                ) : null}
              </>
            ) : null}
          </section>
        );
      })}

      {message ? (
        <div className={`form-message ${message.kind}`} role="status">
          {message.text}
        </div>
      ) : null}

      <div className="editor-actions">
        <CheckboxField
          label="Test before save"
          checked={testBeforeSave}
          onChange={setTestBeforeSave}
        />
        <div className="row-actions">
          <button
            className="button"
            type="button"
            disabled={busy !== null}
            onClick={() => void onTest()}
          >
            {busy === "test" ? "Testing…" : "Test connection"}
          </button>
          <button className="button primary" type="submit" disabled={busy !== null}>
            {busy === "save"
              ? "Saving…"
              : existing
                ? "Save changes"
                : cloneFrom
                  ? "Create clone"
                  : "Create connection"}
          </button>
        </div>
      </div>
    </form>
  );
}
