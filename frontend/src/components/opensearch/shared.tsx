import { useCallback, useState, type ReactNode } from "react";
import {
  errorMessage,
  executeOpenSearchOperation,
  type OpenSearchOperationRequest,
  type OpenSearchOperationResponse,
} from "../../api";
import { useApp } from "../../context";
import CopyButton from "../CopyButton";

export interface RunnerOptions {
  confirm?: string;
  quiet?: boolean;
  onSuccess?: () => void;
}

export interface OpenSearchRunner {
  busy: string;
  error: string;
  result: OpenSearchOperationResponse | null;
  run: (
    operation: string,
    request?: OpenSearchOperationRequest,
    options?: RunnerOptions,
  ) => Promise<OpenSearchOperationResponse | null>;
  clear: () => void;
  setError: (message: string) => void;
}

export function useOpenSearchRunner(connectionId: string): OpenSearchRunner {
  const { notify } = useApp();
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [result, setResult] = useState<OpenSearchOperationResponse | null>(null);

  const run = useCallback(
    async (
      operation: string,
      request: OpenSearchOperationRequest = {},
      options: RunnerOptions = {},
    ) => {
      if (options.confirm && !window.confirm(options.confirm)) return null;
      setBusy(operation);
      setError("");
      try {
        const response = await executeOpenSearchOperation(
          connectionId,
          operation,
          request,
        );
        setResult(response);
        if (!options.quiet) {
          notify(
            `${operation} completed (${response.status_code}, ${response.duration_ms}ms)`,
            "ok",
          );
        }
        options.onSuccess?.();
        return response;
      } catch (err) {
        const message = errorMessage(err, `${operation} failed.`);
        setError(message);
        notify(message, "error");
        return null;
      } finally {
        setBusy("");
      }
    },
    [connectionId, notify],
  );

  const clear = useCallback(() => {
    setError("");
    setResult(null);
  }, []);

  return { busy, error, result, run, clear, setError };
}

export function parseJsonBody(text: string): { value?: unknown; error?: string } {
  const trimmed = text.trim();
  if (!trimmed) return { value: {} };
  try {
    return { value: JSON.parse(trimmed) as unknown };
  } catch (err) {
    return {
      error: `Invalid JSON: ${err instanceof Error ? err.message : "parse failed"}`,
    };
  }
}

export function prettyJson(value: unknown): string {
  if (value === undefined || value === null) return "";
  if (typeof value === "string") {
    try {
      return JSON.stringify(JSON.parse(value) as unknown, null, 2);
    } catch {
      return value;
    }
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

export function TextInput({
  label,
  value,
  onChange,
  placeholder,
  help,
  type = "text",
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  help?: string;
  type?: string;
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

export function TextAreaField({
  label,
  value,
  onChange,
  placeholder,
  rows = 8,
  help,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  rows?: number;
  help?: string;
}) {
  return (
    <label className="field">
      <span>{label}</span>
      <textarea
        className="os-textarea"
        rows={rows}
        value={value}
        placeholder={placeholder}
        spellCheck={false}
        onChange={(event) => onChange(event.target.value)}
      />
      {help ? <small>{help}</small> : null}
    </label>
  );
}

export function ActionBar({ children }: { children: ReactNode }) {
  return <div className="os-actions">{children}</div>;
}

export function ResultBlock({ runner }: { runner: OpenSearchRunner }) {
  if (runner.error) {
    return (
      <div className="form-message error" role="alert">
        {runner.error}
      </div>
    );
  }
  if (!runner.result) return null;
  const response = runner.result;
  const pretty = prettyJson(response.body);
  return (
    <section className="os-result">
      <div className="os-result-head">
        <div>
          <p className="eyebrow">Operation result</p>
          <strong>{response.operation}</strong>
        </div>
        <div className="row-actions">
          <span className="badge badge-muted">{response.class}</span>
          {response.partial_failure ? (
            <span className="badge badge-warn">Partial failure</span>
          ) : null}
          <span className="badge badge-info">HTTP {response.status_code}</span>
          <span className="badge badge-muted">{response.duration_ms} ms</span>
          {pretty ? <CopyButton value={pretty} label="Copy JSON" /> : null}
        </div>
      </div>
      <p className="muted small mono-text">
        {response.method} {response.path} · capability {response.capability}
      </p>
      {pretty ? (
        <pre className="code-block">{pretty}</pre>
      ) : (
        <p className="muted small">The operation returned an empty response.</p>
      )}
    </section>
  );
}

export function ReadOnlyNotice({
  allowWrites,
  canWrite,
  capability,
}: {
  allowWrites: boolean;
  canWrite: boolean;
  capability: string;
}) {
  if (!canWrite) {
    return (
      <div className="form-message info">
        Your role does not allow this write operation ({capability}).
      </div>
    );
  }
  if (!allowWrites) {
    return (
      <div className="form-message info">
        This connection is read-only. Mutations are blocked before any request
        is sent to OpenSearch. Switch access to Read &amp; Write to enable
        write actions.
      </div>
    );
  }
  return null;
}

export function EmptyResult({ label }: { label: string }) {
  return <p className="table-empty">{label}</p>;
}

export function asRecord(value: unknown): Record<string, unknown> | null {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return value as Record<string, unknown>;
  }
  return null;
}

export function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

export function asString(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return "";
}
