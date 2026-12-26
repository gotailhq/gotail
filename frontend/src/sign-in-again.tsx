import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { Button, Modal } from "@heroui/react";
import { api, ApiError, onSignedOut, SIGNED_IN } from "./api";
import { useAuth } from "./auth";
import { hasUnsavedEdits } from "./unsaved";
import { REMEMBER } from "./pages/login";
import { toast } from "./toast";
import { PasswordField } from "./sign-in-layout";

const isWriting = () => !!document.querySelector("[role=dialog], [role=alertdialog]") || !!document.activeElement?.matches("input, textarea, [contenteditable=true]");

// SignInAgain asks for the password, because the sign-in screen would cost what has been typed.
export function SignInAgain() {
  const { user } = useAuth();
  const [isOpen, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const wasClosed = useRef(false);
  const told = useId();

  useEffect(() => {
    onSignedOut((isWrite) => {
      if (!isWrite && !hasUnsavedEdits() && !isWriting()) return false;
      if (isWrite || !wasClosed.current) setOpen(true);
      return true;
    });
    return () => onSignedOut(() => false);
  }, []);

  function close() {
    wasClosed.current = true;
    setOpen(false);
    setPassword("");
    setError("");
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/login", { email: user?.email, password, remember: localStorage.getItem(REMEMBER) ?? "" });
      close();
      wasClosed.current = false;
      window.dispatchEvent(new Event(SIGNED_IN));
      toast("ok", `You are signed in again.${hasUnsavedEdits() ? " Your edits are not saved yet" : ""}`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Login failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal isOpen={isOpen} onOpenChange={close}>
      <Modal.Backdrop isDismissable={false}>
        <Modal.Container placement="center">
          <Modal.Dialog aria-describedby={told} className="sm:max-w-md">
            <Modal.Header>
              <Modal.Heading>You have been signed out</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            <form onSubmit={(e) => void submit(e)}>
              <Modal.Body className="space-y-4">
                <p id={told} className="text-sm text-muted">
                  What you have typed is still here. Sign in as {user?.email} to go on.
                </p>
                <PasswordField name="password-again" label="Password" value={password} onChange={setPassword} autoFocus />
                {error && (
                  <p role="alert" className="text-sm text-danger-soft-foreground">
                    {error}
                  </p>
                )}
              </Modal.Body>
              <Modal.Footer>
                <Button type="submit" isPending={busy} isDisabled={!password}>
                  Sign in
                </Button>
              </Modal.Footer>
            </form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
