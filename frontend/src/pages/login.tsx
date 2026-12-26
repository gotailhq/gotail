import { useState } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { Alert, Button, Checkbox, FieldError, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { AuthLayout, PasswordField } from "../sign-in-layout";
import { askWhoIsIn, useAuth } from "../auth";
import { useDocumentTitle } from "../hooks";
import { useSetup } from "./setup";

// Mirrors RememberedSessionTTL in core/auth/session.go: change both together.
const REMEMBER_DAYS = 30;

export const REMEMBER = "gotail.remember";

// siteAddress is the page of the site that asked for a sign-in with ?next=/archive. Any other site is refused.
export function siteAddress(search: string): string {
  const next = new URLSearchParams(search).get("next");
  if (!next || !URL.canParse(next, window.location.origin)) return "";
  const url = new URL(next, window.location.origin);
  return url.origin === window.location.origin ? url.href : "";
}

export function LoginPage() {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  // Ticked by default, because an editor usually works on their own machine.
  const [remember, setRemember] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();
  const loc = useLocation();
  const from = (loc.state as { from?: string } | null)?.from ?? "/";
  const next = siteAddress(loc.search);
  const { siteName, user, loading } = useAuth();
  const setup = useSetup();
  useDocumentTitle("Sign in");

  // Wait for the session, so that the form does not flash before the redirect.
  if (loading) return null;
  // A page of the site that sends a signed-in account here wants another one.
  if (user && !next) return <Navigate to={from} replace />;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      // The API reads a checkbox as "1" or "".
      await api.post("/login", { email, password, remember: remember ? "1" : "" });
      localStorage.setItem(REMEMBER, remember ? "1" : "");
      if (next) return window.location.replace(next);
      // First, or RequireAuth would still see no user and go back to /login.
      await askWhoIsIn();
      nav(from, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Login failed");
      setBusy(false);
    }
  }

  return (
    <AuthLayout title="Sign in" subtitle={siteName ? `Continue to ${siteName}` : "Continue to the admin"}>
      <form onSubmit={submit} className="space-y-5">
        {setup?.open && (
          <Alert status="accent">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>There is no account yet. To create the first one, open the link that the program has printed in its terminal.</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
        {error && (
          <Alert status="danger" role="alert">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
        <TextField name="email" type="email" value={email} onChange={setEmail} isRequired fullWidth autoFocus>
          <Label>Email</Label>
          <Input autoComplete="username" placeholder="you@example.com" />
          <FieldError />
        </TextField>
        <PasswordField name="password" label="Password" value={password} onChange={setPassword} />
        <div className="mb-3.5 flex w-full items-center justify-between">
          <Checkbox isSelected={remember} onChange={setRemember}>
            <Checkbox.Content className="gap-2">
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span className="text-sm">Remember me</span>
            </Checkbox.Content>
          </Checkbox>
          {/* Not MutedText: its taller line would move the button at every click. */}
          {remember && <span className="text-xs text-muted">Stay signed in for {REMEMBER_DAYS} days</span>}
        </div>
        <Button type="submit" size="lg" fullWidth isPending={busy}>
          {busy ? "Signing in…" : "Sign in"}
        </Button>
      </form>
    </AuthLayout>
  );
}
