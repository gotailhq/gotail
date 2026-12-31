// A dialog with a field or two, which stays open with the reason when the server refuses.

import { useId, useState, type ReactNode } from "react";
import { Button, Modal } from "@heroui/react";
import { ApiError } from "./api";
import { reasonOf } from "./hooks";
import { Asked } from "./parallel";
import { DialogError } from "./ui";

export type Asking = {
  title: string;
  text: string;
  confirmLabel: string;
  isReady: boolean;
  onClose: () => void;
  action: () => Promise<unknown>;
  onRefusedField?: (err: ApiError) => void; // what is wrong is in the form behind it, which goes on from here
};

export function FormDialog({ title, text, confirmLabel, isReady, onClose, action, onRefusedField, children }: Asking & { children: ReactNode }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const told = useId();

  async function confirm() {
    setBusy(true);
    setError("");
    try {
      await action();
      onClose();
    } catch (err) {
      if (onRefusedField && err instanceof ApiError && err.fields.length > 0) return onRefusedField(err);
      setError(err instanceof Asked ? err.message : reasonOf(err, "That did not work."));
      setBusy(false);
    }
  }

  return (
    <Modal isOpen onOpenChange={onClose}>
      <Modal.Backdrop>
        <Modal.Container placement="center">
          <Modal.Dialog aria-describedby={told} className="sm:max-w-md">
            <Modal.Header>
              <Modal.Heading>{title}</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            <Modal.Body className="space-y-4">
              <p id={told} className="text-sm text-muted">
                {text}
              </p>
              {children}
              {error && <DialogError>{error}</DialogError>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" onPress={onClose}>
                Cancel
              </Button>
              <Button isPending={busy} isDisabled={!isReady} onPress={() => void confirm()}>
                {confirmLabel}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
