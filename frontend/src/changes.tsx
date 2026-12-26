// What two versions of a page or an entry have different.

import { Fragment, useId, type ReactNode } from "react";
import { Button, Chip, Modal } from "@heroui/react";
import { useQuery } from "@tanstack/react-query";
import { api } from "./api";
import { apiKey } from "./query";
import type { Change } from "./types";
import { ErrorBanner, MutedText } from "./ui";
import { wordDiff, wordsOf, type Part } from "./worddiff";

const KEEP = 90;

// A long unchanged text is cut to the words next to a change.
function short(text: string, isFirst: boolean, isLast: boolean): string {
  if (text.length <= 3 * KEEP) return text;
  const words = wordsOf(text);
  const upTo = (list: string[]) => {
    let length = 0;
    return list.slice(0, list.findIndex((word) => (length += word.length) > KEEP));
  };
  return `${isFirst ? "" : upTo(words).join("").trimEnd()} … ${isLast ? "" : upTo(words.reverse()).reverse().join("").trimStart()}`;
}

const SPOKEN = { old: " removed: ", new: " added: ", same: " unchanged: " };

// Some screen readers pass over del and ins, and none says where the text goes on. So the words do it, for all of them.
// isWhole is for a text that is new or gone, which its label has said.
function DiffText({ parts, isWhole }: { parts: Part[]; isWhole: boolean }) {
  return (
    <p className="text-sm break-words whitespace-pre-wrap text-foreground">
      {parts.map(({ kind, text }, i) => (
        <Fragment key={i}>
          {!isWhole && (kind !== "same" || (i > 0 && text.trim())) && <span className="sr-only">{SPOKEN[kind]}</span>}
          {kind === "old" ? (
            <del role="presentation" className="rounded-sm bg-danger-soft px-0.5 text-danger-soft-foreground">{text}</del>
          ) : kind === "new" ? (
            <ins role="presentation" className="rounded-sm bg-success-soft px-0.5 text-success-soft-foreground underline underline-offset-2">{text}</ins>
          ) : (
            <span>{short(text, i === 0, i === parts.length - 1)}</span>
          )}
        </Fragment>
      ))}
    </p>
  );
}

function ChangeText({ change }: { change: Change }) {
  const { status, old = "", new: now = "" } = change;
  if (status === "reordered") return <MutedText>The blocks are in another order.</MutedText>;
  if (old === now) return <MutedText>{status === "changed" ? "The text is the same. Its formatting or an option has changed." : "It has no text."}</MutedText>;
  return <DiffText parts={wordDiff(old, now)} isWhole={status !== "changed"} />;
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

// ChangesDialog shows the server's comparison at path, which since gives the older values to.
export function ChangesDialog({ path, version, since, title, note, same, onClose, extra, actions }: {
  path: string;
  version?: string;
  since?: Record<string, string>;
  title: string;
  note?: ReactNode;
  same: string;
  onClose: () => void;
  extra?: ReactNode; // a button beside Close
  actions?: (changes?: Change[]) => ReactNode;
}) {
  const { data, error } = useQuery<{ changes: Change[] }>({ queryKey: [...apiKey(path), version, since], queryFn: () => (since ? api.post(path, since) : api.get(path)), staleTime: 0, gcTime: 0 });
  const changes = data?.changes;
  const told = useId();
  return (
    <Modal isOpen onOpenChange={onClose}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog aria-describedby={note ? told : undefined} className="sm:max-w-2xl">
            <Modal.Header>
              <Modal.Heading>{title}</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            {/* A long one is a stop for the Tab key, so that the arrow keys scroll it. */}
            <Modal.Body ref={(body) => void (body && (body.tabIndex = body.scrollHeight > body.clientHeight ? 0 : -1))} className="max-h-[60vh] space-y-4 overflow-y-auto">
              {note && (
                <div id={told}>
                  <MutedText className="block">{note}</MutedText>
                </div>
              )}
              {error && <ErrorBanner>{error.message}</ErrorBanner>}
              {!changes && !error && <div aria-hidden="true" className="late h-24 animate-pulse rounded-lg bg-surface-secondary" />}
              {changes?.length === 0 && <MutedText className="block">{same}</MutedText>}
              {changes && changes.length > 0 && <ChangeList changes={changes} />}
            </Modal.Body>
            <Modal.Footer>
              {extra}
              <Button variant={actions ? "ghost" : "primary"} className={actions && "max-sm:hidden"} onPress={onClose}>
                {actions ? "Cancel" : "Close"}
              </Button>
              {actions?.(changes)}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
