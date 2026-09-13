import { useState } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Alert, Button, Card, Heading, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { MutedText } from "../ui";
import { useAuth } from "../auth";

export function LoginPage() {
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();
  const loc = useLocation();
  const from = (loc.state as { from?: string } | null)?.from ?? "/";
  const { refresh } = useAuth();

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/login", { email, password });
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
    <div
      className="flex min-h-screen items-center justify-center px-4"
      style={{ backgroundColor: "var(--background-secondary)" }}
    >
      <Card className="w-full max-w-sm">
        <form onSubmit={submit} className="space-y-4">
          <div>
            <Heading level={2} className="tracking-tight">goTail</Heading>
            <MutedText className="mt-1">Sign in to the admin</MutedText>
          </div>
          {error && (
            <Alert status="danger">
              <Alert.Indicator />
              <Alert.Content>
                <Alert.Description>{error}</Alert.Description>
              </Alert.Content>
            </Alert>
          )}
          <TextField name="email" type="email" value={email} onChange={(v) => setEmail(v)} isRequired fullWidth>
            <Label>Email</Label>
            <Input />
          </TextField>
          <TextField name="password" type="password" value={password} onChange={(v) => setPassword(v)} isRequired fullWidth>
            <Label>Password</Label>
            <Input />
          </TextField>
          <Button type="submit" fullWidth isPending={busy}>
            {busy ? "Signing in…" : "Sign in"}
          </Button>
        </form>
      </Card>
    </div>
  );
}
