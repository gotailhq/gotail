// Session state for the SPA. The session is a same-origin cookie managed by
// the Go server; /admin/api/me resolves it on load.

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { api } from "./api";

export type User = { id: number; email: string; is_superuser: boolean };

type AuthState = { user: User | null; siteName: string; loading: boolean };

const AuthContext = createContext<AuthState>({ user: null, siteName: "", loading: true });

export function useAuth() {
  return useContext(AuthContext);
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState>({ user: null, siteName: "", loading: true });
  useEffect(() => {
    api
      .get<{ user: User; site_name: string }>("/me")
      .then((d) => setState({ user: d.user, siteName: d.site_name, loading: false }))
      .catch(() => setState({ user: null, siteName: "", loading: false }));
  }, []);
  return <AuthContext.Provider value={state}>{children}</AuthContext.Provider>;
}

// RequireAuth redirects unauthenticated visitors to /login, remembering where
// they were headed.
export function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();
  const loc = useLocation();
  if (loading) return null; // brief blank while /me resolves
  if (!user) return <Navigate to="/login" replace state={{ from: loc.pathname }} />;
  return children;
}

export async function logout() {
  try {
    await api.post<void>("/logout", undefined);
  } catch {
    // ignore — the client navigates to /login regardless
  }
}
