// The dialogs that ask before something is done, and the buttons that delete.

import { type ReactNode, type SyntheticEvent, useId, useRef, useState } from "react";
import { AlertDialog, Button } from "@heroui/react";
import { BarButton } from "./buttons";
import { TrashIcon } from "./icons";
import { DialogError } from "./ui";
import { useEdits } from "./unsaved";

// Question is the text of a dialog. If it has to be asked for, the button waits for it, and the dialog opens in one piece.
export type Question = ReactNode | (() => Promise<ReactNode>);

// ConfirmDialog asks before an action and shows its failure inside the dialog. Escape is "Cancel",
// but a click outside is not.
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
  body: Question;
  confirmLabel: string;
  danger?: boolean;
  // Renders the opening button. Leave it out to control the dialog with isOpen.
  trigger?: (opener: { isPending: boolean; onPress: () => void }) => ReactNode;
  isOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  action: () => Promise<void> | void;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isShown = isOpen ?? open;
  const told = useId(); // a screen reader says it along with the title, and not only when somebody looks for it
  const [answer, setAnswer] = useState<ReactNode>(null);
  const [asking, setAsking] = useState(false);
  const text = typeof body === "function" ? answer : body;
  const question = useRef(text); // as it was asked, whatever the action has changed below it by now
  if (isShown && !busy) question.current = text;
  // Every close goes through here, so a controlled dialog tells its owner as well.
  const setShown = (next: boolean) => {
    if (next) setError(null);
    setOpen(next);
    onOpenChange?.(next);
  };
  async function ask() {
    if (typeof body === "function") {
      setAsking(true);
      setAnswer(await body());
      setAsking(false);
    }
    setShown(true);
  }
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
      {trigger?.({ isPending: asking, onPress: () => void ask() })}
      <AlertDialog.Backdrop isOpen={isShown} onOpenChange={setShown} isKeyboardDismissDisabled={false}>
        <AlertDialog.Container>
          <AlertDialog.Dialog aria-describedby={told} className="sm:max-w-[440px]">
            <AlertDialog.Header>
              <AlertDialog.Icon status={danger ? "danger" : "warning"} />
              <AlertDialog.Heading className="wrap-anywhere">{title}</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <div id={told} className="text-sm">
                {question.current}
              </div>
              {error && <DialogError className="mt-3 text-xs">{error}</DialogError>}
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

type Deletion = { title: string; body: Question; action: () => Promise<void> };

// ConfirmAction is the button that deletes the record of a form.
export function ConfirmAction({ confirmLabel, ...deletion }: Deletion & { confirmLabel: string }) {
  return (
    <ConfirmDialog
      {...deletion}
      confirmLabel={confirmLabel}
      trigger={(opener) => (
        <BarButton type="button" variant="danger-soft" className="shrink-0" icon={<TrashIcon />} {...opener}>
          Delete
        </BarButton>
      )}
    />
  );
}

// DeleteAction is the one in the row of a list. of is the name of the row.
export function DeleteAction({ label = "Delete", of, ...deletion }: Deletion & { label?: string; of: string }) {
  return (
    <ConfirmDialog
      {...deletion}
      confirmLabel={label}
      trigger={(opener) => (
        <span className="inline-flex" title={label}>
          <Button size="sm" type="button" variant="ghost" className="size-8 min-w-8 rounded-full p-0 text-muted hover:bg-danger-soft hover:text-danger-soft-foreground" aria-label={`${label}: ${of}`} {...opener}>
            <TrashIcon className="size-4" />
          </Button>
        </span>
      )}
    />
  );
}

// useTyped is for a form in a dialog. What somebody has typed there is nowhere else, so whatever leaves the form asks first, and so does the
// screen below it.
export function useTyped(isOpen = true) {
  const [isTyped, setTyped] = useState(false);
  const notice = (e: SyntheticEvent) => e.currentTarget.contains(e.target as Node) && setTyped(true); // and not in a dialog above this one
  const [asked, setAsked] = useState<{ leave: () => void }>();
  useEdits(() => isOpen && isTyped);
  return {
    isTyped,
    setTyped,
    typing: { onInput: notice, onPaste: notice }, // an editor of texts tells its form about a paste a moment later
    leaveBy: (leave: () => void) => (isTyped ? setAsked({ leave }) : leave()),
    question: (
      <ConfirmDialog
        title="Discard what you have typed?"
        body="It has not been saved yet."
        confirmLabel="Discard"
        isOpen={!!asked}
        onOpenChange={() => setAsked(undefined)}
        action={() => asked?.leave()}
      />
    ),
  };
}

// Asks before a blocked navigation throws edits away (see useUnsavedChanges).
export function UnsavedChangesDialog({ guard }: { guard: { blocked: boolean; proceed: () => void; reset: () => void } }) {
  const told = useId();
  if (!guard.blocked) return null;
  return (
    <AlertDialog.Backdrop isOpen onOpenChange={() => guard.reset()} isKeyboardDismissDisabled={false}>
      <AlertDialog.Container>
        <AlertDialog.Dialog aria-describedby={told} className="sm:max-w-[440px]">
          <AlertDialog.Header>
            <AlertDialog.Icon status="warning" />
            <AlertDialog.Heading>Unsaved changes</AlertDialog.Heading>
          </AlertDialog.Header>
          <AlertDialog.Body>
            <p id={told} className="text-sm">This page has edits that have not been saved. Leaving now discards them.</p>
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
