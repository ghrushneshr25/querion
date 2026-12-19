import type { ReactNode } from "react";

export function LoadingCard({ label = "Loading…" }: { label?: string }) {
  return (
    <div className="loading-card">
      <span className="spinner" aria-hidden="true" />
      {label}
    </div>
  );
}

export function ErrorBanner({
  message,
  onRetry,
  title = "Something went wrong.",
}: {
  message: string;
  onRetry?: () => void;
  title?: string;
}) {
  return (
    <div className="banner error inline-banner" role="alert">
      <div className="banner-copy">
        <strong>{title}</strong>
        <span>{message}</span>
      </div>
      {onRetry ? (
        <button className="button small" type="button" onClick={onRetry}>
          Retry
        </button>
      ) : null}
    </div>
  );
}

export function ForbiddenState({
  title = "Access denied",
  message = "Your role does not allow access to this area. Contact an administrator if you need access.",
  children,
}: {
  title?: string;
  message?: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty-state forbidden-state" role="alert">
      <span className="badge badge-danger">Forbidden</span>
      <h3>{title}</h3>
      <p>{message}</p>
      {children}
    </div>
  );
}

export function EmptyState({
  title,
  message,
  children,
}: {
  title: string;
  message?: string;
  children?: ReactNode;
}) {
  return (
    <div className="empty-state">
      <h3>{title}</h3>
      {message ? <p>{message}</p> : null}
      {children}
    </div>
  );
}

export function InlineSpinner({ label = "Loading…" }: { label?: string }) {
  return (
    <span className="inline-spinner">
      <span className="spinner" aria-hidden="true" />
      {label}
    </span>
  );
}

export function FullPageLoading({ label = "Loading…" }: { label?: string }) {
  return (
    <div className="auth-shell">
      <div className="auth-card auth-status-card">
        <img src="/logo-full.png" alt="Querion" className="auth-logo brand-logo-dark" />
        <img src="/logo-light.png" alt="Querion" className="auth-logo brand-logo-light" />
        <span className="inline-spinner">
          <span className="spinner" aria-hidden="true" />
          {label}
        </span>
      </div>
    </div>
  );
}

export function FullPageError({
  message,
  onRetry,
}: {
  message: string;
  onRetry?: () => void;
}) {
  return (
    <div className="auth-shell">
      <div className="auth-card auth-status-card">
        <img src="/logo-full.png" alt="Querion" className="auth-logo brand-logo-dark" />
        <img src="/logo-light.png" alt="Querion" className="auth-logo brand-logo-light" />
        <span className="badge badge-danger">Unavailable</span>
        <h2>Could not reach Querion</h2>
        <p className="auth-muted">{message}</p>
        {onRetry ? (
          <button className="button primary" type="button" onClick={onRetry}>
            Retry
          </button>
        ) : null}
      </div>
    </div>
  );
}
