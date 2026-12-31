import { useState } from "react";
import { Button, Label, TextArea, TextField } from "@heroui/react";
import { PERM, useCan } from "./auth";
import { FormDialog, type Asking } from "./form-dialog";
import { usePoll } from "./hooks";
import { CheckIcon, HistoryIcon, ReturnIcon } from "./icons";
import { useApiQuery } from "./query";
import type { PageRow, Review } from "./types";
import { StateBanner, When } from "./ui";
import { useEdits } from "./unsaved";

type Reviewed = PageRow & { request: Review };

// useReviews asks again every minute, so that a new request shows up by itself.
export function useReviews() {
  const enabled = useCan()(PERM.pageView);
  const { data, refetch } = useApiQuery<{ waiting: Reviewed[]; sent_back: Reviewed[] }>("/reviews", { enabled });
  usePoll(() => enabled && refetch(), 60);
  return data;
}

export type ReviewActions = {
  see: () => void;
  submit: () => void;
  withdraw: () => void;
  approve: () => void;
  sendBack: () => void;
};

// reviewTitle is what a banner begins with.
export function reviewTitle({ status, own, submitted_by, decided_by }: Review) {
  if (status !== "waiting") return `${decided_by || "Somebody"} sent it back`;
  return own ? "You asked for a review" : `${submitted_by || "Somebody"} asks for a review`;
}

export function ReviewBanner({ review, busy, on }: { review: Review; busy: boolean; on: ReviewActions }) {
  const can = useCan();
  const waiting = review.status === "waiting";
  const decides = waiting && !review.own;
  const words = waiting ? review.note : review.comment;
  return (
    <StateBanner
      label="Review"
      icon={waiting ? <HistoryIcon className="size-5" /> : <ReturnIcon className="size-5" />}
      isBad={!waiting}
      actions={
        <>
          {decides && can(PERM.pageApprove) && (
            <Button size="sm" isPending={busy} onPress={on.approve}>
              <CheckIcon className="size-4" />
              Approve and publish
            </Button>
          )}
          {!waiting && can(PERM.pageEdit) && (
            <Button size="sm" isPending={busy} onPress={on.submit}>
              Submit again
            </Button>
          )}
          <Button size="sm" variant="outline" onPress={on.see}>
            See what changes
          </Button>
          {decides && can(PERM.pageReject) && (
            <Button size="sm" variant="danger-soft" isPending={busy} onPress={on.sendBack}>
              Send back
            </Button>
          )}
          {waiting && review.own && (
            <Button size="sm" variant="ghost" isPending={busy} onPress={on.withdraw}>
              Withdraw
            </Button>
          )}
        </>
      }
    >
      <p>
        <span className="font-semibold">{reviewTitle(review)}</span> · <span className="text-muted"><When at={waiting ? review.submitted_at : review.decided_at} /></span>
      </p>
      {words && <p className="mt-1 break-words whitespace-pre-wrap text-muted">“{words}”</p>}
    </StateBanner>
  );
}

export function NoteDialog({ label, required = false, words: kept, action, ...dialog }: Omit<Asking, "isReady" | "action"> & {
  label: string;
  required?: boolean;
  words: { current: string };
  action: (words: string) => Promise<unknown>;
}) {
  const [words, show] = useState(kept.current);
  const setWords = (words: string) => show((kept.current = words));
  useEdits(() => !!words.trim());
  async function send() {
    await action(words.trim());
    kept.current = "";
  }
  return (
    <FormDialog {...dialog} isReady={!required || !!words.trim()} action={send}>
      <TextField fullWidth autoFocus value={words} onChange={setWords}>
        <Label>{label}</Label>
        <TextArea rows={4} />
      </TextField>
    </FormDialog>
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
          {r.decided_at && (
            <p>
              <span className="font-medium">{r.decided_by || "Somebody"}</span> {DECIDED[r.comment ? "rejected" : r.status]} <When at={r.decided_at} />
              {r.comment && <span className="text-muted">: “{r.comment}”</span>}
            </p>
          )}
        </li>
      ))}
    </ul>
  );
}
