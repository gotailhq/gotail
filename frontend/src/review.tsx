import { useState, type ReactNode } from "react";
import { Button, Label, Modal, TextArea, TextField } from "@heroui/react";
import { ApiError } from "./api";
import { PERM, useCan } from "./auth";
import { formatDateTime, parseServerTime, timeAgo } from "./format";
import { usePoll } from "./hooks";
import { CheckIcon, HistoryIcon, ReturnIcon } from "./icons";
import { Asked } from "./parallel";
import { useApiQuery } from "./query";
import type { PageRow, Review } from "./types";

type Reviewed = PageRow & { request: Review };

// useReviews asks again every minute, so that a new request shows up by itself.
export function useReviews() {
  const enabled = useCan()(PERM.pageView);
  const { data, refetch } = useApiQuery<{ waiting: Reviewed[]; sent_back: Reviewed[] }>("/reviews", { enabled });
  usePoll(() => enabled && refetch(), 60);
  return data;
}

const When = ({ at }: { at?: string }) => <span title={formatDateTime(parseServerTime(at ?? ""))}>{timeAgo(parseServerTime(at ?? ""))}</span>;

export type ReviewActions = {
  see: () => void;
  submit: () => void;
  withdraw: () => void;
  approve: () => void;
  sendBack: () => void;
};

export function ReviewBanner({ review, busy, on }: { review: Review; busy: boolean; on: ReviewActions }) {
  const can = useCan();
  const waiting = review.status === "waiting";
  const decides = waiting && !review.own;
  const [icon, tint, text]: [ReactNode, string, ReactNode] = waiting
    ? [<HistoryIcon className="size-5" />, "bg-accent-soft text-accent-soft-foreground", review.own ? "You asked for a review" : `${review.submitted_by || "Somebody"} asks for a review`]
    : [<ReturnIcon className="size-5" />, "bg-danger-soft text-danger-soft-foreground", `${review.decided_by || "Somebody"} sent it back`];
  const words = waiting ? review.note : review.comment;
  return (
    <section aria-label="Review" className="mb-5 flex max-w-3xl gap-3.5 rounded-3xl border border-border bg-surface p-4 text-sm shadow-sm">
      <span className={`grid size-9 shrink-0 place-items-center rounded-full ${tint}`}>{icon}</span>
      <div className="min-w-0 flex-1">
        <p>
          <span className="font-semibold">{text}</span> · <span className="text-muted"><When at={waiting ? review.submitted_at : review.decided_at} /></span>
        </p>
        {words && <p className="mt-1 break-words whitespace-pre-wrap text-muted">“{words}”</p>}
        <div className="mt-3 flex flex-wrap gap-2">
          {decides && can(PERM.pageApprove) && (
            <Button size="sm" isDisabled={busy} onPress={on.approve}>
              <CheckIcon className="size-4" />
              Approve and publish
            </Button>
          )}
          {!waiting && can(PERM.pageEdit) && (
            <Button size="sm" isDisabled={busy} onPress={on.submit}>
              Submit again
            </Button>
          )}
          <Button size="sm" variant="outline" onPress={on.see}>
            See what changes
          </Button>
          {decides && can(PERM.pageReject) && (
            <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={on.sendBack}>
              Send back
            </Button>
          )}
          {waiting && review.own && (
            <Button size="sm" variant="ghost" isDisabled={busy} onPress={on.withdraw}>
              Withdraw
            </Button>
          )}
        </div>
      </div>
    </section>
  );
}

export function NoteDialog({ title, text, label, confirmLabel, required = false, words: kept, onClose, action }: {
  title: string;
  text: string;
  label: string;
  confirmLabel: string;
  required?: boolean;
  words: { current: string };
  onClose: () => void;
  action: (words: string) => Promise<void>;
}) {
  const [words, show] = useState(kept.current);
  const setWords = (words: string) => show((kept.current = words));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function confirm() {
    setBusy(true);
    setError("");
    try {
      await action(words.trim());
      kept.current = "";
      onClose();
    } catch (err) {
      if (!(err instanceof Asked)) setError(err instanceof ApiError ? err.message : "That did not work.");
      setBusy(false);
    }
  }

  return (
    <Modal isOpen onOpenChange={onClose}>
      <Modal.Backdrop>
        <Modal.Container placement="center">
          <Modal.Dialog className="sm:max-w-md">
            <Modal.Header>
              <Modal.Heading>{title}</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close" />
            </Modal.Header>
            <Modal.Body className="space-y-4">
              <p className="text-sm text-muted">{text}</p>
              <TextField fullWidth autoFocus value={words} onChange={setWords}>
                <Label>{label}</Label>
                <TextArea rows={4} />
              </TextField>
              {error && (
                <p role="alert" className="text-sm text-danger-soft-foreground">
                  {error}
                </p>
              )}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="ghost" onPress={onClose}>
                Cancel
              </Button>
              <Button isPending={busy} isDisabled={required && !words.trim()} onPress={() => void confirm()}>
                {confirmLabel}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

const DECIDED = { approved: "approved it", rejected: "sent it back", withdrawn: "withdrew it", waiting: "" };

export function ReviewStory({ pageId }: { pageId: string }) {
  const { data } = useApiQuery<{ reviews: Review[] }>(`/pages/${pageId}/reviews`, { staleTime: 0 });
  if (!data?.reviews.length) return null;
  return (
    <ul aria-label="Reviews" className="mb-6 divide-y divide-separator rounded-2xl border border-border bg-surface text-sm">
      {data.reviews.map((r, i) => (
        <li key={i} className="space-y-1 px-4 py-3">
          <p>
            <span className="font-medium">{r.submitted_by || "Somebody"}</span> asked for a review <When at={r.submitted_at} />
            {r.note && <span className="text-muted">: “{r.note}”</span>}
          </p>
          {r.decided_by && (
            <p>
              <span className="font-medium">{r.decided_by}</span> {DECIDED[r.comment ? "rejected" : r.status]} <When at={r.decided_at} />
              {r.comment && <span className="text-muted">: “{r.comment}”</span>}
            </p>
          )}
        </li>
      ))}
    </ul>
  );
}
