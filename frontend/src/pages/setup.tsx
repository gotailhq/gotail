import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Alert, Button, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { AuthLayout, MutedText, PasswordField } from "../ui";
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
        {/* Centered, unlike a form's fields: this card is one message under a
            centered heading, with nothing below it to line up with. */}
        <MutedText className="text-center">
          No setup link found. On first start the server prints a one-time setup URL to its terminal output — open that link to create
          the first admin account.
        </MutedText>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Create the first admin" subtitle="No admin account exists yet.">
      <form onSubmit={submit} className="space-y-5">
        {error && (
          <Alert status="danger">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
        {/* Name first, then the credentials: this screen introduces an account,
            and the account has a name before it has a way in. The cursor lands
            in the first field, not in the second one. */}
        <div className="flex flex-wrap gap-3">
          <TextField className="min-w-32 flex-1" name="firstName" value={firstName} onChange={setFirstName} autoFocus>
            <Label>First name</Label>
            <Input autoComplete="given-name" />
          </TextField>
          <TextField className="min-w-32 flex-1" name="lastName" value={lastName} onChange={setLastName}>
            <Label>Last name</Label>
            <Input autoComplete="family-name" />
          </TextField>
        </div>
        <TextField name="email" type="email" value={email} onChange={setEmail} isRequired fullWidth>
          <Label>Email</Label>
          <Input autoComplete="username" placeholder="you@example.com" />
        </TextField>
        <PasswordField
          name="password"
          label="Password"
          value={password}
          onChange={setPassword}
          autoComplete="new-password"
          placeholder="Choose a strong password"
        />
        <Button type="submit" size="lg" fullWidth isPending={busy}>
          {busy ? "Creating account…" : "Create account"}
        </Button>
        <MutedText className="text-center">This link works once and disappears after the account exists.</MutedText>
      </form>
    </AuthLayout>
  );
}
