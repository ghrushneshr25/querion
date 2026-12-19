import type { ReactNode } from "react";
import ThemeToggle from "./ThemeToggle";

export default function AuthLayout({
  title,
  subtitle,
  children,
  footer,
}: {
  title: string;
  subtitle?: string;
  children: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <div className="auth-shell">
      <div className="auth-theme">
        <ThemeToggle />
      </div>
      <div className="auth-card">
        <div className="auth-brand">
          <img src="/logo-full.png" alt="Querion" className="brand-logo brand-logo-dark" />
          <img src="/logo-light.png" alt="Querion" className="brand-logo brand-logo-light" />
        </div>
        <div className="auth-heading">
          <p className="eyebrow">Querion dashboard</p>
          <h1>{title}</h1>
          {subtitle ? <p className="auth-muted">{subtitle}</p> : null}
        </div>
        <div className="auth-body">{children}</div>
        {footer ? <div className="auth-footer">{footer}</div> : null}
      </div>
    </div>
  );
}
