import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { APIError } from "../api";
import { useApp } from "../context";
import { paramScalar } from "../format";
import type {
  AWSConfig,
  Connection,
  Credentials,
  Profile,
  ProfileEntry,
} from "../types";

const SSL_MODES = ["verify-full", "verify-ca", "require", "prefer", "allow", "disable"];
const PROVIDERS = [
  ["inline", "Inline / environment"],
  ["aws_secrets_manager", "AWS Secrets Manager"],
  ["aws_iam", "AWS IAM"],
] as const;
const TUNNEL_DOCUMENT = "AWS-StartPortForwardingSessionToRemoteHost";

function emptyProfile(): Profile {
  return {
    name: "",
    connection: {
      engine: "postgres",
      host: "127.0.0.1",
      port: 5432,
      database: "",
      user: "",
      sslmode: "verify-full",
      sslrootcert: "system",
    },
    credentials: { provider: "inline", password: "" },
    allow_writes: false,
    max_rows: 1000,
  };
}

function cloneProfile(profile: Profile): Profile {
  return JSON.parse(JSON.stringify(profile)) as Profile;
}

function caSource(profile: Profile): string {
  const ca = (profile.connection.sslrootcert || "").toLowerCase();
  if (ca === "aws-rds" || ca === "aws-rds-global") return "aws-rds";
  if (!ca || ca === "system") {
    return profile.aws?.ssm_tunnel ? "aws-rds" : "system";
  }
  return "custom";
}

interface TunnelFields {
  awsProfile: string;
  awsRegion: string;
  target: string;
  document: string;
  remoteHost: string;
  remotePort: string;
  localPort: string;
  insecureTLS: boolean;
}

function tunnelFrom(profile: Profile): TunnelFields {
  const tunnel = profile.aws?.ssm_tunnel;
  return {
    awsProfile: profile.aws?.profile ?? "",
    awsRegion: profile.aws?.region ?? "",
    target: tunnel?.target ?? "",
    document: tunnel?.document_name || TUNNEL_DOCUMENT,
    remoteHost: paramScalar(tunnel?.parameters, "host"),
    remotePort: paramScalar(tunnel?.parameters, "portNumber") || "5432",
    localPort: paramScalar(tunnel?.parameters, "localPortNumber"),
    insecureTLS: Boolean(profile.connection.allow_insecure_tunnel_tls),
  };
}

function TextField({
  label,
  value,
  onChange,
  type = "text",
  placeholder,
  help,
}: {
  label: string;
  value: string | number;
  onChange: (value: string) => void;
  type?: string;
  placeholder?: string;
  help?: string;
}) {
  return (
    <label className="field">
      <span>{label}</span>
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

function SelectField({
  label,
  value,
  onChange,
  children,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      <select value={value} onChange={(event) => onChange(event.target.value)}>
        {children}
      </select>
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

export default function ConnectionForm({ existing }: { existing?: ProfileEntry }) {
  const { save, testDraft, notify, state } = useApp();
  const navigate = useNavigate();
  const activeRef = useRef(true);
  const baselineRevision = useRef(state?.store.revision ?? "");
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
  const initial = existing?.profile ?? emptyProfile();
  const existingPassword = initial.credentials.password ?? "";
  const [profile, setProfile] = useState<Profile>(() => cloneProfile(initial));
  const [envRef, setEnvRef] = useState(
    initial.credentials.provider === "inline" && existingPassword.startsWith("${")
      ? existingPassword
      : "",
  );
  const [password, setPassword] = useState(
    initial.credentials.provider === "inline" && !existingPassword.startsWith("${")
      ? existingPassword
      : "",
  );
  const [ca, setCa] = useState(() => caSource(initial));
  const [caPath, setCaPath] = useState(
    caSource(initial) === "custom" ? initial.connection.sslrootcert ?? "" : "",
  );
  const [tunnelEnabled, setTunnelEnabled] = useState(
    Boolean(existing?.profile.aws?.ssm_tunnel),
  );
  const [tunnel, setTunnel] = useState<TunnelFields>(() => tunnelFrom(initial));
  const [testBeforeSave, setTestBeforeSave] = useState(true);
  const [busy, setBusy] = useState<"test" | "save" | null>(null);
  const [message, setMessage] = useState<{
    kind: "ok" | "error" | "info";
    text: string;
  } | null>(null);

  const hasStoredSecret = Boolean(existing?.has_inline_secret);
  const provider = profile.credentials.provider;

  function updateConnection<K extends keyof Connection>(key: K, value: Connection[K]) {
    setProfile((current) => ({
      ...current,
      connection: { ...current.connection, [key]: value },
    }));
  }

  function updateCredentials<K extends keyof Credentials>(key: K, value: Credentials[K]) {
    setProfile((current) => ({
      ...current,
      credentials: { ...current.credentials, [key]: value },
    }));
  }

  function updateTunnel<K extends keyof TunnelFields>(key: K, value: TunnelFields[K]) {
    setTunnel((current) => ({ ...current, [key]: value }));
  }

  function normalizeEnvRef(value: string): string {
    const trimmed = value.trim();
    if (!trimmed) return "";
    if (trimmed.startsWith("${") && trimmed.endsWith("}")) return trimmed;
    return `\${${trimmed}}`;
  }

  function buildProfile(): Profile {
    const next = cloneProfile(profile);
    next.name = next.name.trim();
    next.connection.engine = (next.connection.engine || "postgres").trim() || "postgres";
    next.connection.host = (next.connection.host || "127.0.0.1").trim() || "127.0.0.1";
    next.connection.port = Number(next.connection.port) || 0;
    next.connection.database = next.connection.database.trim();
    next.connection.user = next.connection.user.trim();
    if (ca === "aws-rds") next.connection.sslrootcert = "aws-rds";
    else if (ca === "system") next.connection.sslrootcert = "system";
    else next.connection.sslrootcert = caPath.trim();

    next.max_rows = Number(next.max_rows) || 1000;
    next.allow_writes = Boolean(next.allow_writes);
    next.connection.allow_insecure_tunnel_tls = tunnelEnabled && tunnel.insecureTLS;

    if (next.credentials.provider === "inline") {
      delete next.credentials.secret_id;
      delete next.credentials.profile;
      delete next.credentials.region;
      delete next.credentials.username_field;
      delete next.credentials.password_field;
      delete next.credentials.version_stage;
      if (password) next.credentials.password = password;
      else if (envRef.trim()) next.credentials.password = normalizeEnvRef(envRef);
      else if (existing && existingPassword) next.credentials.password = existingPassword;
      else next.credentials.password = "";
    } else {
      delete next.credentials.password;
      next.credentials.profile = (next.credentials.profile || "").trim();
      next.credentials.region = (next.credentials.region || "").trim();
      if (next.credentials.provider === "aws_secrets_manager") {
        next.credentials.username_field =
          next.credentials.username_field?.trim() || "username";
        next.credentials.password_field =
          next.credentials.password_field?.trim() || "password";
        next.credentials.version_stage =
          next.credentials.version_stage?.trim() || "AWSCURRENT";
        next.connection.user = "";
      }
      if (next.credentials.provider === "aws_iam") {
        delete next.credentials.secret_id;
        delete next.credentials.username_field;
        delete next.credentials.password_field;
        delete next.credentials.version_stage;
      }
    }

    if (tunnelEnabled) {
      const parameters: Record<string, unknown> = {
        host: [tunnel.remoteHost.trim()],
        portNumber: [tunnel.remotePort.trim() || "5432"],
      };
      if (tunnel.localPort.trim()) {
        parameters.localPortNumber = [tunnel.localPort.trim()];
      }
      const aws: AWSConfig = {
        profile: tunnel.awsProfile.trim(),
        region: tunnel.awsRegion.trim(),
        ssm_tunnel: {
          target: tunnel.target.trim(),
          document_name: tunnel.document.trim() || TUNNEL_DOCUMENT,
          parameters,
        },
      };
      next.aws = aws;
    } else {
      delete next.aws;
    }

    if (!existing) delete next.id;
    return next;
  }

  function validate(candidate: Profile): string | null {
    if (!candidate.name) return "Name is required.";
    if (!candidate.connection.database) return "Database is required.";
    if (ca === "custom" && !caPath.trim()) return "CA bundle path is required.";
    if (
      candidate.credentials.provider === "aws_secrets_manager" &&
      !candidate.credentials.secret_id?.trim()
    ) {
      return "Secret ID is required.";
    }
    if (tunnelEnabled) {
      if (!tunnel.awsProfile.trim()) return "AWS profile is required.";
      if (!tunnel.target.trim()) return "SSM target is required.";
      if (!tunnel.remoteHost.trim()) return "Remote host is required.";
    }
    return null;
  }

  async function onTest() {
    const candidate = buildProfile();
    const problem = validate(candidate);
    if (problem) {
      setMessage({ kind: "error", text: problem });
      return;
    }
    setBusy("test");
    setMessage({ kind: "info", text: "Testing connection through the daemon…" });
    try {
      const result = await testDraft(candidate);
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
        text: err instanceof Error ? err.message : "Connection test failed.",
      });
    } finally {
      if (activeRef.current) setBusy(null);
    }
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    const candidate = buildProfile();
    const problem = validate(candidate);
    if (problem) {
      setMessage({ kind: "error", text: problem });
      return;
    }

    setBusy("save");
    setMessage(null);
    try {
      if (testBeforeSave) {
        setMessage({ kind: "info", text: "Testing before save…" });
        const result = await testDraft(candidate);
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
        existing?.profile.id,
        baselineRevision.current || undefined,
      );
      if (!activeRef.current) return;
      if (existing?.profile.id) {
        navigate(`/connections/${existing.profile.id}`);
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
          text: err instanceof Error ? err.message : "Save failed.",
        });
      }
    } finally {
      if (activeRef.current) setBusy(null);
    }
  }

  return (
    <form className="editor" noValidate onSubmit={(event) => void onSubmit(event)}>
      <div className="editor-head">
        <div>
          <h2>{existing ? `Edit ${existing.profile.name}` : "New connection"}</h2>
          <p>
            The daemon validates the draft before the store is changed. Writes
            remain disabled unless explicitly allowed.
          </p>
        </div>
      </div>

      <section className="form-section">
        <h3>Connection</h3>
        <div className="form-grid">
          <TextField
            label="Name"
            value={profile.name}
            onChange={(value) => setProfile({ ...profile, name: value })}
            placeholder="production"
          />
          <TextField
            label="Engine"
            value={profile.connection.engine || "postgres"}
            onChange={(value) => updateConnection("engine", value)}
          />
          <TextField
            label="Host"
            value={profile.connection.host}
            onChange={(value) => updateConnection("host", value)}
          />
          <TextField
            label="Port"
            type="number"
            value={profile.connection.port}
            onChange={(value) => updateConnection("port", Number(value))}
          />
          <TextField
            label="Database"
            value={profile.connection.database}
            onChange={(value) => updateConnection("database", value)}
          />
          {provider !== "aws_secrets_manager" ? (
            <TextField
              label="User"
              value={profile.connection.user}
              onChange={(value) => updateConnection("user", value)}
              help="Database user; omitted for Secrets Manager profiles."
            />
          ) : null}
          <SelectField
            label="SSL mode"
            value={profile.connection.sslmode || "verify-full"}
            onChange={(value) => updateConnection("sslmode", value)}
          >
            {SSL_MODES.map((mode) => (
              <option key={mode} value={mode}>
                {mode}
              </option>
            ))}
          </SelectField>
          <SelectField label="CA source" value={ca} onChange={setCa}>
            <option value="system">System roots</option>
            <option value="aws-rds">AWS RDS (embedded)</option>
            <option value="custom">Custom file</option>
          </SelectField>
          {ca === "custom" ? (
            <TextField
              label="CA bundle path"
              value={caPath}
              onChange={setCaPath}
              placeholder="/path/to/ca.pem"
            />
          ) : null}
          <TextField
            label="Client cert"
            value={profile.connection.sslcert || ""}
            onChange={(value) => updateConnection("sslcert", value)}
          />
          <TextField
            label="Client key"
            value={profile.connection.sslkey || ""}
            onChange={(value) => updateConnection("sslkey", value)}
          />
          <TextField
            label="Max rows"
            type="number"
            value={profile.max_rows}
            onChange={(value) => setProfile({ ...profile, max_rows: Number(value) })}
            help="Applied to read queries."
          />
        </div>
        <CheckboxField
          label="Allow INSERT / UPDATE / DELETE"
          checked={profile.allow_writes}
          onChange={(checked) => setProfile({ ...profile, allow_writes: checked })}
          help="DML is rejected unless this is enabled. DDL is always rejected."
        />
      </section>

      <section className="form-section">
        <h3>Authentication</h3>
        <div className="form-grid">
          <SelectField
            label="Credential provider"
            value={profile.credentials.provider}
            onChange={(value) => updateCredentials("provider", value)}
          >
            {PROVIDERS.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </SelectField>
          {provider === "inline" ? (
            <>
              <TextField
                label="Environment reference"
                value={envRef}
                onChange={setEnvRef}
                placeholder="PGPASSWORD or ${PGPASSWORD}"
                help="Preferred over storing a raw password."
              />
              <TextField
                label="Raw password"
                type="password"
                value={password}
                onChange={setPassword}
                placeholder={
                  hasStoredSecret
                    ? "Stored secret — leave blank to keep"
                    : "Leave blank to keep an existing secret"
                }
              />
            </>
          ) : null}
          {provider === "aws_secrets_manager" ? (
            <>
              <TextField
                label="Secret ID or ARN"
                value={profile.credentials.secret_id || ""}
                onChange={(value) => updateCredentials("secret_id", value)}
              />
              <TextField
                label="Username field"
                value={profile.credentials.username_field || "username"}
                onChange={(value) => updateCredentials("username_field", value)}
              />
              <TextField
                label="Password field"
                value={profile.credentials.password_field || "password"}
                onChange={(value) => updateCredentials("password_field", value)}
              />
              <TextField
                label="Version stage"
                value={profile.credentials.version_stage || "AWSCURRENT"}
                onChange={(value) => updateCredentials("version_stage", value)}
              />
            </>
          ) : null}
          {provider === "aws_secrets_manager" || provider === "aws_iam" ? (
            <>
              <TextField
                label="AWS profile"
                value={profile.credentials.profile || ""}
                onChange={(value) => updateCredentials("profile", value)}
              />
              <TextField
                label="AWS region"
                value={profile.credentials.region || ""}
                onChange={(value) => updateCredentials("region", value)}
              />
            </>
          ) : null}
        </div>
      </section>

      <section className="form-section">
        <h3>SSM tunnel</h3>
        <CheckboxField
          label="Use AWS SSM port forwarding"
          checked={tunnelEnabled}
          onChange={setTunnelEnabled}
          help="Requires the AWS CLI and Session Manager plugin on this machine."
        />
        {tunnelEnabled ? (
          <div className="form-grid tunnel-grid">
            <TextField
              label="AWS profile"
              value={tunnel.awsProfile}
              onChange={(value) => updateTunnel("awsProfile", value)}
            />
            <TextField
              label="AWS region"
              value={tunnel.awsRegion}
              onChange={(value) => updateTunnel("awsRegion", value)}
            />
            <TextField
              label="Target"
              value={tunnel.target}
              placeholder="i-0123456789abcdef0"
              onChange={(value) => updateTunnel("target", value)}
            />
            <TextField
              label="SSM document"
              value={tunnel.document}
              onChange={(value) => updateTunnel("document", value)}
            />
            <TextField
              label="Remote host"
              value={tunnel.remoteHost}
              onChange={(value) => updateTunnel("remoteHost", value)}
            />
            <TextField
              label="Remote port"
              value={tunnel.remotePort}
              onChange={(value) => updateTunnel("remotePort", value)}
            />
            <TextField
              label="Local port"
              value={tunnel.localPort}
              placeholder="ephemeral"
              onChange={(value) => updateTunnel("localPort", value)}
              help="Must match the connection port when both are set."
            />
            <CheckboxField
              label="Allow insecure tunnel TLS"
              checked={tunnel.insecureTLS}
              onChange={(value) => updateTunnel("insecureTLS", value)}
              help="Only for trusted local use when sslmode cannot verify through the tunnel."
            />
          </div>
        ) : null}
      </section>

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
            {busy === "save" ? "Saving…" : existing ? "Save changes" : "Create connection"}
          </button>
        </div>
      </div>
    </form>
  );
}
