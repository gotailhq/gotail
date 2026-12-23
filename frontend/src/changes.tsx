// What two versions of a page or an entry have different.

import type { ReactNode } from "react";
import { Button, Chip, Modal } from "@heroui/react";
import { useApiQuery } from "./query";
import type { Change } from "./types";
import { ErrorBanner, MutedText } from "./ui";
import { wordDiff, type Part } from "./worddiff";

const KEEP = 90;

// A long unchanged text is cut to what is next to a change.
function short(text: string, isFirst: boolean, isLast: boolean): string {
  if (text.length <= 3 * KEEP) return text;
  return `${isFirst ? "" : text.slice(0, KEEP)} … ${isLast ? "" : text.slice(-KEEP)}`;
}

function DiffText({ parts }: { parts: Part[] }) {
  return (
    <p className="text-sm break-words whitespace-pre-wrap text-foreground">
      {parts.map(({ kind, text }, i) => {
        if (kind === "old") return <del key={i} className="rounded-sm bg-danger-soft px-0.5 text-danger-soft-foreground">{text}</del>;
        if (kind === "new") return <ins key={i} className="rounded-sm bg-success-soft px-0.5 text-success-soft-foreground no-underline">{text}</ins>;
        return <span key={i}>{short(text, i === 0, i === parts.length - 1)}</span>;
      })}
    </p>
  );
}

function ChangeText({ change }: { change: Change }) {
  const { status, old = "", new: now = "" } = change;
  if (status === "reordered") return <MutedText>The blocks are in another order.</MutedText>;
  if (old === now) return <MutedText>{status === "changed" ? "The text is the same. Its formatting or an option has changed." : "It has no text."}</MutedText>;
  return <DiffText parts={wordDiff(old, now)} />;
}

export function ChangeList({ changes }: { changes: Change[] }) {
  return (
    <ul aria-label="Changes" className="divide-y divide-separator">
      {changes.map((c, i) => (
        <li key={i} className="space-y-1.5 py-3 first:pt-0 last:pb-0">
          <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-foreground">
            {c.label}
            {c.status === "added" && <Chip size="sm" color="success" variant="soft">Added</Chip>}
            {c.status === "removed" && <Chip size="sm" color="danger" variant="soft">Removed</Chip>}
          </p>
          <ChangeText change={c} />
        </li>
      ))}
    </ul>
  );
}

// ChangesDialog compares two versions. path is the answer of the server's comparison.
export function ChangesDialog({ path, title, note, same, onClose, action }: {
  path: string;
  title: string;
  note?: ReactNode;
  // Said when there is no difference.
  same: string;
  onClose: () => void;
  action?: { label: string; isBusy: boolean; run: () => void };
}) {
  const { data, error } = useApiQuery<{ changes: Change[] }>(path, { staleTime: 0 });
  const changes = data?.changes;
  return (
    <Modal isOpen onOpenChange={onClose}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog className="sm:max-w-2xl">
            <Modal.Header>
              <Modal.Heading>{title}</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            <Modal.Body className="max-h-[60vh] space-y-4 overflow-y-auto">
              {note && <MutedText className="block">{note}</MutedText>}
              {error && <ErrorBanner>{error.message}</ErrorBanner>}
              {!changes && !error && <div aria-hidden="true" className="late h-24 animate-pulse rounded-lg bg-surface-secondary" />}
              {changes?.length === 0 && <MutedText className="block">{same}</MutedText>}
              {changes && changes.length > 0 && <ChangeList changes={changes} />}
            </Modal.Body>
            <Modal.Footer>
              <Button variant={action ? "ghost" : "primary"} onPress={onClose}>
                {action ? "Cancel" : "Close"}
              </Button>
              {action && (
                <Button isPending={action.isBusy} isDisabled={!changes?.length} onPress={action.run}>
                  {action.label}
                </Button>
              )}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
