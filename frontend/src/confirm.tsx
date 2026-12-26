// The dialogs that ask before something is done, and the buttons that delete.

import { type ReactNode, useRef, useState } from "react";
import { AlertDialog, Button } from "@heroui/react";
import { BarButton } from "./buttons";
import { TrashIcon } from "./icons";

// ConfirmDialog asks before an action and shows its failure inside the dialog. HeroUI does
// not close it on Escape or a click outside.
export function ConfirmDialog({
  title,
  body,
  confirmLabel,
  danger = true,
  trigger,
  isOpen,
  onOpenChange,
  action,
}: {
  title: string;
  body: ReactNode;
  confirmLabel: string;
  danger?: boolean;
  // Renders the opening button. Leave it out to control the dialog with isOpen.
  trigger?: (open: () => void) => ReactNode;
  isOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  action: () => Promise<void> | void;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isShown = isOpen ?? open;
  const question = useRef(body); // as it was asked, whatever the action has changed below it by now
  if (isShown && !busy) question.current = body;
  // Every close goes through here, so a controlled dialog tells its owner as well.
  const setShown = (next: boolean) => {
    if (next) setError(null);
    setOpen(next);
    onOpenChange?.(next);
  };
  async function confirm() {
    setError(null);
    setBusy(true);
    try {
      await action();
      setShown(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Action failed");
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      {trigger?.(() => setShown(true))}
      <AlertDialog.Backdrop isOpen={isShown} onOpenChange={setShown}>
        <AlertDialog.Container>
          <AlertDialog.Dialog className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status={danger ? "danger" : "warning"} />
              <AlertDialog.Heading>{title}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <div className="text-sm">{question.current}</div>
              {error && (
                <p className="mt-3 text-xs text-danger-soft-foreground" role="alert">
                  {error}
                </p>
              )}
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" type="button" variant="ghost">
                Cancel
              </Button>
              <Button
                isPending={busy}
                type="button"
                variant={danger ? "danger" : "primary"}
                onPress={() => void confirm()}
              >
                {confirmLabel}
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </>
  );
}

type Deletion = { title: string; body: ReactNode; action: () => Promise<void> };

// ConfirmAction is the button that deletes the record of a form.
export function ConfirmAction({ confirmLabel, ...deletion }: Deletion & { confirmLabel: string }) {
  return (
    <ConfirmDialog
      {...deletion}
      confirmLabel={confirmLabel}
      trigger={(open) => (
        <BarButton type="button" variant="danger-soft" className="shrink-0" icon={<TrashIcon />} onPress={open}>
          Delete
        </BarButton>
      )}
    />
  );
}

// DeleteAction is the one in the row of a list.
export function DeleteAction({ label = "Delete", ...deletion }: Deletion & { label?: string }) {
  return (
    <ConfirmDialog
      {...deletion}
      confirmLabel={label}
      trigger={(open) => (
        <span className="inline-flex" title={label}>
          <Button size="sm" type="button" variant="ghost" className="size-8 min-w-8 rounded-full p-0 text-muted hover:bg-danger-soft hover:text-danger-soft-foreground" aria-label={label} onPress={open}>
            <TrashIcon className="size-4" />
          </Button>
        </span>
      )}
    />
  );
}

// Asks before a blocked navigation throws edits away (see useUnsavedChanges).
export function UnsavedChangesDialog({ guard }: { guard: { blocked: boolean; proceed: () => void; reset: () => void } }) {
  if (!guard.blocked) return null;
  return (
    <AlertDialog.Backdrop isOpen onOpenChange={() => guard.reset()}>
      <AlertDialog.Container>
        <AlertDialog.Dialog className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>Unsaved changes</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p className="text-sm">This page has edits that have not been saved. Leaving now discards them.</p>
          </AlertDialog.Body>
          <AlertDialog.Footer>
            <Button type="button" variant="primary" onPress={guard.reset}>
              Keep editing
            </Button>
            <Button type="button" variant="danger" onPress={guard.proceed}>
              Discard changes
            </Button>
          </AlertDialog.Footer>
        </AlertDialog.Dialog>
      </AlertDialog.Container>
    </AlertDialog.Backdrop>
  );
}
