import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import * as authApi from "../api/auth";
import { APIError, errorMessage, setUnauthorizedHandler } from "../api/client";
import type {
  AccessLevel,
  Capability,
  SessionResponse,
} from "../types";
import {
  canCapability,
  canEditConnection as canEditConnectionFor,
  isAdminSession,
  resolveAccessLevel,
} from "../permissions";

interface AuthContextValue {
  session: SessionResponse | null;
  loading: boolean;
  error: string;
  isAdmin: boolean;
  isPersonal: boolean;
  can: (capability: Capability, connectionId?: string) => boolean;
  canEditConnection: (connectionId: string) => boolean;
  accessLevel: (connectionId: string) => AccessLevel | "none";
  setConnectionAccessMap: (map: Record<string, AccessLevel>) => void;
  logout: () => Promise<void>;
  retry: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<SessionResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [connectionOverrides, setConnectionOverrides] = useState<
    Record<string, AccessLevel>
  >({});

  const bootstrap = useCallback(async () => {
    setLoading(true);
    try {
      const next = await authApi.getSession();
      if (next.authenticated !== false) {
        setSession(next);
        setError("");
      } else {
        setSession(null);
        setError("");
      }
    } catch (err) {
      if (err instanceof APIError && err.status === 401) {
        setSession(null);
        setError("");
      } else {
        setSession(null);
        setError(errorMessage(err, "Could not reach the Querion daemon."));
      }
    } finally {
      setLoading(false);
    }
  }, []);

  const logout = useCallback(async () => {
    try {
      await authApi.logout();
    } catch {
      // Clear local UI state even if the backend session already expired.
    } finally {
      setSession(null);
      setConnectionOverrides({});
    }
  }, []);

  const setConnectionAccessMap = useCallback(
    (map: Record<string, AccessLevel>) => {
      setConnectionOverrides((previous) => {
        const previousKeys = Object.keys(previous);
        const nextKeys = Object.keys(map);
        if (
          previousKeys.length === nextKeys.length &&
          nextKeys.every((key) => previous[key] === map[key])
        ) {
          return previous;
        }
        return map;
      });
    },
    [],
  );

  useEffect(() => {
    setUnauthorizedHandler((err) => {
      if (err.status === 401) {
        setSession(null);
      }
    });
    void bootstrap();
    return () => setUnauthorizedHandler(null);
  }, [bootstrap]);

  const isAdmin = useMemo(() => isAdminSession(session), [session]);
  const isPersonal = session?.edition === "personal";

  const accessLevel = useCallback(
    (connectionId: string): AccessLevel | "none" =>
      resolveAccessLevel(session, connectionOverrides, connectionId),
    [connectionOverrides, session],
  );

  const can = useCallback(
    (capability: Capability, connectionId?: string): boolean =>
      canCapability(session, connectionOverrides, capability, connectionId),
    [connectionOverrides, session],
  );

  const canEditConnection = useCallback(
    (connectionId: string): boolean =>
      canEditConnectionFor(session, connectionOverrides, connectionId),
    [connectionOverrides, session],
  );

  const value = useMemo<AuthContextValue>(
    () => ({
      session,
      loading,
      error,
      isAdmin,
      isPersonal,
      can,
      canEditConnection,
      accessLevel,
      setConnectionAccessMap,
      logout,
      retry: bootstrap,
    }),
    [
      accessLevel,
      bootstrap,
      can,
      canEditConnection,
      error,
      isAdmin,
      isPersonal,
      loading,
      logout,
      session,
      setConnectionAccessMap,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) throw new Error("useAuth must be used inside AuthProvider");
  return value;
}
