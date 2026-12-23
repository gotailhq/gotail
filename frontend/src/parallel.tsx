// Two people at one record. What somebody else has changed comes in by itself, but it waits
// while there are unsaved edits.

import { useEffect, useState } from "react";
import { Button } from "@heroui/react";
import { ApiError } from "./api";
import { ChangesDialog } from "./changes";
import type { FormState } from "./fields";
import { parseServerTime, timeAgo } from "./format";
import { useFormState } from "./formstate";
import { usePoll } from "./hooks";
import { WarningIcon } from "./icons";
import { useApiQuery } from "./query";
import { useToast } from "./toast";
import type { FieldView } from "./types";

type Shared = { fields: FieldView[]; version?: string; changed?: { by: string; at: string; own: boolean } | null };

export type Others = {
  path: string;
  noun: string;
  form: FormState;
  newer?: Shared; // the version that waits
  gone: boolean;
  isAsking: boolean;
  ask: (open: boolean) => void;
  answer: (keep: boolean) => void;
};

// Asked says that a save was refused because of a newer version, and that the question is open.
export class Asked extends Error {}

function news({ changed }: Shared, noun: string): string {
  if (changed?.own) return `You changed this ${noun} in another window`;
  return changed ? `${changed.by || "Somebody"} changed this ${noun}` : `This ${noun} has changed`;
}

export function useShared<D extends Shared>(path: string, noun: string, opts: (data?: D) => { excludePageId?: number; readOnly?: boolean }) {
  const { data: newest, error, refetch } = useApiQuery<D>(path);
  // What the form shows, and the answer that it is from.
  const [{ data, from, isSaved }, hold] = useState<{ data?: D; from?: D; isSaved?: boolean }>({ data: newest, from: newest });
  const [arrived, setArrived] = useState<D>();
  const [isSending, setSending] = useState(false);
  const [isAsking, ask] = useState(false);
  const form = useFormState(data?.fields ?? [], opts(data));
  const toast = useToast();

  const isOther = !!newest && !!data && newest.version !== data.version;
  const waits = isOther && form.dirty;
  if (newest && newest !== from && !waits) {
    // Without news the fields are left alone. After a save the server may have tidied them.
    const isSame = !!data?.version && !isOther && !isSaved;
    hold({ data: isSame ? { ...newest, fields: data.fields } : newest, from: newest });
    if (isOther) setArrived(newest);
  }
  useEffect(() => {
    if (arrived && !arrived.changed?.own) toast("ok", `${news(arrived, noun)}. This is the new version.`);
  }, [arrived]);
  usePoll(() => data?.version && refetch(), 20);

  // send gets the query that names the version which the edits belong to.
  async function submit<A>(send: (body: Record<string, string>, query: string) => Promise<A>): Promise<A> {
    if (waits) {
      ask(true);
      throw new Asked();
    }
    setSending(true);
    try {
      const answer = await form.submit((body) => send(body, data?.version ? `?version=${data.version}` : ""));
      const { version } = (answer ?? {}) as { version?: string };
      hold((h) => ({ ...h, data: h.data && version ? { ...h.data, version } : h.data, isSaved: true }));
      return answer;
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 412)) throw err;
      const now = await refetch();
      if (now.error || now.data?.version === data?.version) throw err;
      ask(true);
      throw new Asked();
    } finally {
      setSending(false);
    }
  }

  const gone = error instanceof ApiError && error.status === 404;
  const others: Others = {
    path,
    noun,
    form,
    newer: waits && !isSending ? newest : undefined,
    gone: gone && form.dirty,
    isAsking,
    ask,
    answer: (keep) => {
      if (keep) form.join(newest!.fields);
      else form.discard();
      hold({ data: newest, from: newest });
      ask(false);
    },
  };
  return { data: gone && !form.dirty ? undefined : data, error, refetch, form, submit, others };
}

const list = new Intl.ListFormat("en");

export function OthersNotice({ others }: { others: Others }) {
  const { path, noun, form, newer, gone, isAsking, ask, answer } = others;
  const toast = useToast();
  if (!newer && !gone) return null;
  const both = newer ? form.clashes(newer.fields).map((f) => f.label) : [];
  return (
    <div role="status" className="border-b border-border bg-warning-soft text-warning-soft-foreground">
      <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2 text-sm sm:px-6 lg:px-8">
        <WarningIcon className="size-4 shrink-0" />
        {newer ? (
          <>
            <span className="min-w-0 flex-1">
              {news(newer, noun)}
              {newer.changed && ` ${timeAgo(parseServerTime(newer.changed.at))}`}.
            </span>
            <Button size="sm" variant="outline" onPress={() => ask(true)}>
              See what changed
            </Button>
          </>
        ) : (
          `This ${noun} has been deleted, so your edits cannot be saved.`
        )}
      </div>
      {newer && isAsking && (
        <ChangesDialog
          path={`${path}/changes`}
          since={form.loaded}
          title={news(newer, noun)}
          note={
            both.length > 0
              ? `You have also changed ${list.format(both)}. If you keep your edits, they win where both of you changed the same thing, and the other version stays in the history.`
              : "None of this touches your edits. If you keep them, these changes come in as well."
          }
          same="Its content is the same again."
          onClose={() => ask(false)}
          actions={() => (
            <>
              <Button variant="danger-soft" onPress={() => answer(false)}>
                Discard my edits
              </Button>
              <Button
                onPress={() => {
                  answer(true);
                  toast("ok", "Your edits are kept, and not saved yet");
                }}
              >
                Keep my edits
              </Button>
            </>
          )}
        />
      )}
    </div>
  );
}
