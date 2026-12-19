import { useEffect, useState, type FormEvent } from "react";
import { Navigate, useLocation, useSearchParams } from "react-router-dom";
import {
  getAuthConfig,
  getAuthProviders,
  localLogin,
  type AuthConfig,
  type AuthProvider,
} from "../api/auth";
import { errorMessage } from "../api/client";
import { useAuth } from "../auth/AuthContext";
import AuthLayout from "../components/AuthLayout";
import { FullPageLoading } from "../components/States";

interface LoginLocationState {
  from?: string;
}

export default function LoginPage() {
  const { session, loading, error, retry } = useAuth();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const [config, setConfig] = useState<AuthConfig | null>(null);
  const [providers, setProviders] = useState<AuthProvider[]>([]);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");

  const locationState = location.state as LoginLocationState | null;
  const from =
    locationState?.from &&
    locationState.from.startsWith("/") &&
    !locationState.from.startsWith("//") &&
    locationState.from !== "/login"
      ? locationState.from
      : "/";

  useEffect(() => {
    let active = true;
    void Promise.all([
      getAuthConfig().catch(() => ({}) as AuthConfig),
      getAuthProviders().catch(() => [] as AuthProvider[]),
    ]).then(([cfg, provs]) => {
      if (!active) return;
      setConfig(cfg);
      setProviders(provs);
    });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    const queryError = searchParams.get("error");
    if (queryError) setFormError(queryError);
  }, [searchParams]);

  if (loading) return <FullPageLoading label="Checking your session…" />;
  if (session) return <Navigate to={from} replace />;

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!username.trim() || !password) {
      setFormError("Enter your username and password.");
      return;
    }
    setBusy(true);
    setFormError("");
    try {
      await localLogin(username.trim(), password);
      await retry();
    } catch (err) {
      setFormError(errorMessage(err, "Sign-in failed."));
    } finally {
      setBusy(false);
    }
  }

  const edition = config?.edition ?? "commercial";
  const isPersonal = edition === "personal";
  const showLocal = isPersonal || config?.allow_local_auth !== false;
  const personalPassword = isPersonal && config?.auth_mode === "password";
  const personalNeedsSetup = personalPassword && config?.configured === false;

  return (
    <AuthLayout
      title="Sign in to Querion"
      subtitle={
        isPersonal
          ? "Personal edition runs locally with optional simple access protection."
          : "Sign in with your Querion username and password, or continue with a configured SSO provider."
      }
    >
      {error || formError ? (
        <div className="form-message error" role="alert">
          {formError || error}
        </div>
      ) : null}
      {personalNeedsSetup ? (
        <div className="form-message info" role="status">
          No personal credentials are configured yet. Run{" "}
          <code>querion auth setup --username &lt;name&gt; --password &lt;pass&gt;</code>{" "}
          on this machine, then sign in here.
        </div>
      ) : null}
      {showLocal ? (
        <form className="auth-form" onSubmit={(event) => void onSubmit(event)}>
          <label className="field">
            <span>Username or email</span>
            <input
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              autoComplete="username"
              autoFocus
            />
          </label>
          <label className="field">
            <span>Password</span>
            <input
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              autoComplete="current-password"
            />
          </label>
          <button className="button primary auth-submit" type="submit" disabled={busy}>
            {busy ? "Signing in…" : "Sign in"}
          </button>
        </form>
      ) : null}
      {!isPersonal && providers.length > 0 ? (
        <div className="auth-sso">
          <p className="auth-muted small">Or continue with single sign-on</p>
          {providers.map((provider) => (
            <a
              key={provider.slug}
              className="button auth-sso-button"
              href={`/auth/oidc/${encodeURIComponent(provider.slug)}/start`}
            >
              Sign in with {provider.name}
            </a>
          ))}
        </div>
      ) : null}
      <p className="auth-muted small">
        {isPersonal
          ? "Personal edition stores connections in a local SQLite database on this machine."
          : "Querion supports local username/password accounts and direct OIDC SSO providers configured by an administrator."}
      </p>
    </AuthLayout>
  );
}
