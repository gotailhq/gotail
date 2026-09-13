import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Alert, Button, Card, Heading, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { MutedText } from "../ui";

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
      <div
        className="flex min-h-screen items-center justify-center px-4"
        style={{ backgroundColor: "var(--background-secondary)" }}
      >
        <Card className="w-full max-w-sm">
          <Heading level={2} className="tracking-tight">goTail</Heading>
          <MutedText>
            No setup link found. On first start the server prints a one-time setup URL to its
            terminal output — open that link to create the first admin account.
          </MutedText>
        </Card>
      </div>
    );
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
            <MutedText className="mt-1">No admin account exists yet. Create the first one:</MutedText>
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
          <TextField name="firstName" value={firstName} onChange={(v) => setFirstName(v)} fullWidth>
            <Label>First name</Label>
            <Input />
          </TextField>
          <TextField name="lastName" value={lastName} onChange={(v) => setLastName(v)} fullWidth>
            <Label>Last name</Label>
            <Input />
          </TextField>
          <Button type="submit" fullWidth isPending={busy}>
            {busy ? "Creating admin…" : "Create admin"}
          </Button>
        </form>
      </Card>
    </div>
  );
}
