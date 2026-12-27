import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Alert, Button, FieldError, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { askWhoIsIn, signIn } from "../auth";
import { AuthLayout, PasswordField } from "../sign-in-layout";
import { MutedText } from "../ui";
import { useDocumentTitle } from "../hooks";
import { answerApi, useApiQuery } from "../query";

export const useSetup = () => useApiQuery<{ open: boolean }>("/setup").data;

// The server prints the link here, with a one-time token, while no superuser exists.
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
  const setup = useSetup();
  useDocumentTitle("Create the first admin");

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/setup", { token, email, password, first_name: firstName, last_name: lastName });
      answerApi("/setup", { open: false }); // or the sign-in screen would say that there is no account yet
      await signIn(email, password, true).then(askWhoIsIn, () => {}); // or the sign-in screen comes next
      nav("/", { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Setup failed");
      setBusy(false);
    }
  }

  if (setup && !setup.open && !busy) {
    return (
      <AuthLayout title="There is an account already" subtitle="This link has done its work.">
        <Button size="lg" fullWidth onPress={() => nav("/login")}>
          Sign in
        </Button>
      </AuthLayout>
    );
  }
  if (!token) {
    return (
      <AuthLayout title="Setup link required">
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
          <Alert status="danger" role="alert">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Description>{error}</Alert.Description>
            </Alert.Content>
          </Alert>
        )}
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
          <FieldError />
        </TextField>
        <PasswordField
          name="password"
          label="Password"
          value={password}
          onChange={setPassword}
          autoComplete="new-password"
          placeholder="At least 8 characters"
        />
        <Button type="submit" size="lg" fullWidth isPending={busy}>
          {busy ? "Creating account…" : "Create account"}
        </Button>
        <MutedText className="text-center">This link works once and disappears after the account exists.</MutedText>
      </form>
    </AuthLayout>
  );
}
