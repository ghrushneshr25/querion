import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import * as api from "./api";
import type {
  Profile,
  ProfileEntry,
  ReloadApply,
  SavedResponse,
  StateResponse,
  TestResult,
} from "./types";

interface Toast {
  message: string;
  kind: "ok" | "error" | "info";
}

interface AppContextValue {
  state: StateResponse | null;
  entries: ProfileEntry[];
  loading: boolean;
  error: string;
  pending: boolean;
  toast: Toast | null;
  refresh: () => Promise<void>;
  save: (profile: Profile, profileId?: string) => Promise<SavedResponse>;
  remove: (profileId: string) => Promise<SavedResponse>;
  testDraft: (profile: Profile) => Promise<TestResult>;
  testSaved: (profileId: string) => Promise<TestResult>;
  apply: () => Promise<ReloadApply>;
  notify: (message: string, kind?: Toast["kind"]) => void;
  dismissToast: () => void;
}

const AppContext = createContext<AppContextValue | null>(null);

export function AppProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<StateResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [toast, setToast] = useState<Toast | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const mounted = useRef(true);

  const notify = useCallback(
    (message: string, kind: Toast["kind"] = "info") => {
      setToast({ message, kind });
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => setToast(null), 6000);
    },
    [],
  );

  const dismissToast = useCallback(() => {
    window.clearTimeout(timer.current);
    setToast(null);
  }, []);

  const refresh = useCallback(async () => {
    try {
      const next = await api.getState();
      if (!mounted.current) return;
      setState(next);
      setError("");
    } catch (err) {
      if (!mounted.current) return;
      setError(err instanceof Error ? err.message : "Could not load state.");
    } finally {
      if (mounted.current) setLoading(false);
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    void refresh();
    const poll = window.setInterval(() => void refresh(), 20000);
    return () => {
      mounted.current = false;
      window.clearInterval(poll);
      window.clearTimeout(timer.current);
    };
  }, [refresh]);

  const save = useCallback(
    async (profile: Profile, profileId?: string) => {
      if (!state) throw new Error("State is not loaded.");
      const result = await api.saveProfile(
        profile,
        state.store.revision,
        profileId,
      );
      await refresh();
      if (result.applied) {
        notify(`Saved and applied generation ${result.generation}.`, "ok");
      } else if (result.apply_error) {
        notify(`Saved, but apply failed: ${result.apply_error}`, "error");
      } else {
        notify("Saved. The daemon is offline; apply when it reconnects.", "info");
      }
      return result;
    },
    [notify, refresh, state],
  );

  const remove = useCallback(
    async (profileId: string) => {
      if (!state) throw new Error("State is not loaded.");
      const result = await api.deleteProfile(profileId, state.store.revision);
      await refresh();
      notify(result.applied ? "Connection removed and applied." : "Connection removed.", result.applied ? "ok" : "info");
      return result;
    },
    [notify, refresh, state],
  );

  const testDraft = useCallback(async (profile: Profile) => {
    const result = await api.testDraft(profile);
    return result;
  }, []);

  const testSaved = useCallback(async (profileId: string) => {
    return api.testSaved(profileId);
  }, []);

  const apply = useCallback(async () => {
    if (!state) throw new Error("State is not loaded.");
    const result = await api.applyChanges(
      state.store.revision,
      state.store.content_hash,
    );
    await refresh();
    notify(`Applied generation ${result.generation}.`, "ok");
    return result;
  }, [notify, refresh, state]);

  const pending = Boolean(
    state &&
      state.daemon.ok &&
      state.store.revision &&
      state.daemon.store_revision &&
      state.store.revision !== state.daemon.store_revision,
  );

  const value = useMemo<AppContextValue>(
    () => ({
      state,
      entries: state?.profiles ?? [],
      loading,
      error,
      pending,
      toast,
      refresh,
      save,
      remove,
      testDraft,
      testSaved,
      apply,
      notify,
      dismissToast,
    }),
    [
      apply,
      dismissToast,
      error,
      loading,
      notify,
      pending,
      refresh,
      remove,
      save,
      state,
      testDraft,
      testSaved,
      toast,
    ],
  );

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

export function useApp(): AppContextValue {
  const value = useContext(AppContext);
  if (!value) throw new Error("useApp must be used inside AppProvider");
  return value;
}
