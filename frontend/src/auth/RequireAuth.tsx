import type { ReactNode } from "react";
import { Navigate, Outlet, useLocation } from "react-router-dom";
import {
  ForbiddenState,
  FullPageError,
  FullPageLoading,
} from "../components/States";
import type { Capability } from "../types";
import { useAuth } from "./AuthContext";

export function RequireAuth() {
  const { session, loading, error, retry } = useAuth();
  const location = useLocation();

  if (loading) return <FullPageLoading label="Checking your session…" />;
  if (error && !session) {
    return <FullPageError message={error} onRetry={() => void retry()} />;
  }
  if (!session) {
    const from = `${location.pathname}${location.search}`;
    return <Navigate to="/login" replace state={{ from }} />;
  }
  return <Outlet />;
}

export function RequireCapability({
  capability,
  title,
  message,
  children,
}: {
  capability: Capability;
  title?: string;
  message?: string;
  children: ReactNode;
}) {
  const { can } = useAuth();
  if (!can(capability)) {
    return (
      <section className="page">
        <ForbiddenState title={title} message={message} />
      </section>
    );
  }
  return <>{children}</>;
}
