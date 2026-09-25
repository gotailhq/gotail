import { useState } from "react";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { Alert, Button, Checkbox, Input, InputGroup, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { AuthLayout } from "../ui";
import { useAuth } from "../auth";
import { useDocumentTitle } from "../hooks";
import { EyeIcon, EyeSlashIcon } from "../icons";

// What "remember me" is worth, said next to the box while it is ticked. It
// mirrors RememberedSessionTTL in core/auth/session.go (30 days): change one and
// you change the other.
const REMEMBER_DAYS = 30;

export function LoginPage() {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  // Ticked by default: an admin is usually on their own machine, and being
  // signed out by closing the browser is the surprise, not the safe choice. The
  // box is there for the times it is not their machine.
  const [remember, setRemember] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();
  const loc = useLocation();
  const from = (loc.state as { from?: string } | null)?.from ?? "/";
  const { refresh, siteName, user, loading } = useAuth();
  useDocumentTitle("Sign in");

  // A signed-in visitor who lands here — a bookmark, the back button, an old
  // tab — is sent on instead of being asked for a password they already gave.
  // Nothing is painted until the session is known, so the form never flashes
  // for someone who is about to be redirected away from it.
  if (loading) return null;
  if (user) return <Navigate to={from} replace />;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      // "remember" follows the checkbox convention the rest of the admin uses
      // for checkboxes: "1" when ticked, "" when not.
      await api.post("/login", { email, password, remember: remember ? "1" : "" });
      // Re-resolve the session before navigating; otherwise RequireAuth
      // still sees user === null (from the mount-time /me call) and bounces
      // straight back to /login.
      await refresh();
      nav(from, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Login failed");
      setBusy(false);
    }
  }

  return (
    <AuthLayout title="Sign in" subtitle={siteName ? `Continue to ${siteName}` : "Continue to the admin"}>
      <form onSubmit={submit} className="space-y-5">
        {error && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
        <TextField name="email" type="email" value={email} onChange={setEmail} isRequired fullWidth autoFocus>
          <Label>Email</Label>
          <Input autoComplete="username" placeholder="you@example.com" />
        </TextField>
        <TextField name="password" value={password} onChange={setPassword} isRequired fullWidth>
          <Label>Password</Label>
          {/* A password nobody can read back is the one field on a sign-in form
              people get wrong; the toggle is the cheap fix. type="button" keeps
              it from submitting the form it sits in. The suffix keeps its own
              padding on both sides — the divider is its left border, so trimming
              one side only jams the icon against the edge — just less of it than
              the default 12px, which leaves the eye floating in its own box. */}
          <InputGroup>
            <InputGroup.Input type={showPassword ? "text" : "password"} autoComplete="current-password" />
            <InputGroup.Suffix className="px-2">
              <Button
                type="button"
                isIconOnly
                size="sm"
                variant="ghost"
                aria-label={showPassword ? "Hide password" : "Show password"}
                onPress={() => setShowPassword((visible) => !visible)}
              >
                {showPassword ? <EyeSlashIcon /> : <EyeIcon />}
              </Button>
            </InputGroup.Suffix>
          </InputGroup>
        </TextField>
        {/* The box on the left, what it buys on the right — and only while it is
            ticked: explaining a choice nobody has made is just noise. gap-2 pulls
            the label in from HeroUI's default 12px; mb-3.5 pulls the button up
            from the form's uniform 20px row gap. */}
        <div className="mb-3.5 flex w-full items-center justify-between">
          <Checkbox isSelected={remember} onChange={setRemember}>
            <Checkbox.Content className="gap-2">
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              <span className="text-sm">Remember me</span>
            </Checkbox.Content>
          </Checkbox>
          {/* A plain span, not MutedText: the typography block brings a margin
              with it, and a margin that appears and disappears moves the button
              by 2px every time the box is clicked. text-xs is 16px inside this
              20px row, so the line fits whether it is there or not. */}
          {remember && <span className="text-xs text-muted">Stay signed in for {REMEMBER_DAYS} days</span>}
        </div>
        <Button type="submit" size="lg" fullWidth isPending={busy}>
          {busy ? "Signing in…" : "Sign in"}
        </Button>
      </form>
    </AuthLayout>
  );
}
