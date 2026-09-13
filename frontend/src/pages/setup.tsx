import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Alert, Button, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { AuthLayout, MutedText } from "../ui";
import { useDocumentTitle } from "../hooks";

// First-admin setup screen. The server prints a one-time link of the form
// /admin/setup?token=... on first start; this page reads the token from the
// URL and posts it to /admin/api/setup, which disappears once any superuser
// exists.
export function SetupPage() {
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();
  useDocumentTitle("Create the first admin");

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/setup", { token, email, password, first_name: firstName, last_name: lastName });
      nav("/login", { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Setup failed");
      setBusy(false);
    }
  }

  if (!token) {
    return (
      <AuthLayout title="Setup link required">
        <MutedText>
          No setup link found. On first start the server prints a one-time setup URL to its terminal output — open that link to create
          the first admin account.
        </MutedText>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Create the first admin" subtitle="No admin account exists yet.">
      <form onSubmit={submit} className="space-y-4">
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
        <TextField name="password" type="password" value={password} onChange={setPassword} isRequired fullWidth>
          <Label>Password</Label>
          <Input autoComplete="new-password" placeholder="Choose a strong password" />
        </TextField>
        <div className="flex flex-wrap gap-3">
          <TextField className="min-w-32 flex-1" name="firstName" value={firstName} onChange={setFirstName}>
            <Label>First name</Label>
            <Input />
          </TextField>
          <TextField className="min-w-32 flex-1" name="lastName" value={lastName} onChange={setLastName}>
            <Label>Last name</Label>
            <Input />
          </TextField>
        </div>
        <Button type="submit" fullWidth isPending={busy}>
          {busy ? "Creating admin…" : "Create admin"}
        </Button>
        <MutedText className="text-center">This link works once and disappears after the account exists.</MutedText>
      </form>
    </AuthLayout>
  );
}
