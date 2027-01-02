// Two people at one record. What somebody else has changed comes in by itself, but it waits
// for unsaved edits, and for a reviewer, who approves only what they have seen.

import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { Button } from "@heroui/react";
import { ApiError } from "./api";
import { ChangesDialog } from "./changes";
import { andList, relativeTime } from "./format";
import { useFormState, type FormState } from "./formstate";
import { Stopped, usePoll } from "./hooks";
import { answerApi, stopApi, useApiQuery } from "./query";
import { toast } from "./toast";
import { ALL_LISTS, undo } from "./trash";
import type { FieldView } from "./types";
import { BarNotice } from "./form-layout";

type Shared = { fields: FieldView[]; version?: string; changed?: { by: string; at: string; own: boolean } | null };

type Options = { readOnly?: boolean; reviews?: boolean };

export type Others = {
  path: string;
  noun: string;
  form: FormState;
  newer?: Shared; // the version that waits
  also?: string;
  gone: boolean;
  trashed: number; // the entry in the trash bin, if it is there and this account may restore it
  isAsking: boolean;
  ask: (open: boolean) => void;
  answer: (keep: boolean) => void;
};

// Asked says that a request was refused because of what somebody else has done, and that the screen shows it. Its
// message is for a dialog that covers the screen.
export class Asked extends Stopped {}

function news({ changed }: Shared, noun: string): string {
  if (changed?.own) return `You changed this ${noun} in another window`;
  return changed ? `${changed.by || "Somebody"} changed this ${noun}` : `This ${noun} has changed`;
}

const isGone = (error: Error | null): error is ApiError => error instanceof ApiError && error.status === 404;

// alsoNew says what else a new version of somebody else has changed, in a sentence.
export function useShared<D extends Shared>(path: string, noun: string, options: (data?: D) => Options, alsoNew?: (was: D, is: D) => string | undefined) {
  const { data: newest, error, refetch } = useApiQuery<D>(path);
  // The answer that the fields on the screen are from. now has it before React has drawn it.
  const [seen, setSeen] = useState(newest);
  const now = useRef(seen);
  const [arrived, setArrived] = useState<{ is: D; also?: string }>();
  const [isSending, setSending] = useState(false);
  const [isAsking, ask] = useState(false);
  const { reviews = false, ...opts } = options(newest ?? seen);
  const form = useFormState(seen?.fields ?? [], opts);

  const isOther = !!newest && !!seen && newest.version !== seen.version;
  // When the answer to a save gets lost, the version of somebody else is one's own: there is nothing to decide.
  const waits = isOther && (form.dirty ? !form.isIn(newest.fields) : reviews);
  const also = isOther ? alsoNew?.(seen, newest) : undefined;
  if (newest && newest !== seen && !waits) {
    setSeen(newest);
    if (isOther) setArrived({ is: newest, also });
  }
  useLayoutEffect(() => void (now.current = seen), [seen]);
  useEffect(() => {
    if (arrived && !arrived.is.changed?.own) toast("ok", `${news(arrived.is, noun)}. This is the new version.`, { description: arrived.also });
  }, [arrived]);
  useEffect(() => {
    if (!waits) ask(false);
  }, [waits]);
  const look = () => seen?.version && !isSending && refetch();
  usePoll(look, 20);

  async function send<A>(run: (query: string) => Promise<A>, isAboutContent = true): Promise<A> {
    if (form.isLeft) throw new Stopped();
    if (waits && isAboutContent) {
      ask(true);
      throw new Asked();
    }
    try {
      return await run(isAboutContent && now.current?.version ? `?version=${now.current.version}` : "");
    } catch (err) {
      if (!(err instanceof ApiError && [404, 412].includes(err.status))) throw err;
      const { data, error } = await refetch();
      if (isGone(error)) throw new Asked(`This ${noun} has been deleted.`);
      if (error || data?.version === now.current?.version || !(form.dirty || reviews)) throw err;
      if (form.dirty && form.isIn(data!.fields)) return run(isAboutContent ? `?version=${data!.version}` : "");
      ask(true);
      throw new Asked();
    }
  }

  async function submit<A>(run: (body: Record<string, string>, query: string) => Promise<A>): Promise<A> {
    setSending(true);
    try {
      await stopApi(path); // what is read before the save would look like news after it
      const answer = await send((query) => form.submit((body) => run(body, query)));
      const saved = answer as D | undefined;
      if (saved?.fields) {
        answerApi(path, saved);
        setSeen((now.current = saved));
        if (saved.changed?.own === false) setArrived({ is: saved });
      }
      return answer;
    } finally {
      setSending(false);
    }
  }

  const gone = isGone(error);
  const others: Others = {
    path,
    noun,
    form,
    newer: waits && !isSending ? newest : undefined,
    also,
    gone: gone && form.dirty,
    trashed: isGone(error) ? error.trashed : 0,
    isAsking,
    ask,
    answer: (keep) => {
      if (keep) form.join(newest!.fields);
      else form.discard();
      setSeen(newest);
    },
  };
  // All but the fields is as new as it can be, such as whether the page is online.
  const data = waits ? { ...newest, fields: seen.fields, version: seen.version } : seen;
  return { data: gone && !form.dirty ? undefined : data, error, refetch, look, form, send, submit, others };
}

function RestoreButton({ entry }: { entry: number }) {
  const [isBusy, setBusy] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  // It goes away once the record is back, and the keyboard goes to the button that saves.
  useLayoutEffect(() => {
    const own = button.current!;
    const save = own.closest(".action-bar")?.querySelector<HTMLElement>(".bar-row button");
    return () => void (document.activeElement === own && save?.focus({ preventScroll: true }));
  }, []);
  async function restore() {
    setBusy(true);
    await undo([{ id: entry, title: "" }], ALL_LISTS);
    setBusy(false);
  }
  return (
    <Button ref={button} size="sm" variant="outline" isPending={isBusy} onPress={restore}>
      Restore
    </Button>
  );
}

export function OthersNotice({ others }: { others: Others }) {
  const { path, noun, form, newer, also, gone, trashed, isAsking, ask, answer } = others;
  useSyncExternalStore(form.observe, () => newer && form.values);
  const arriving = useSyncExternalStore(form.observe, () => (newer ? form.arriving : ""));
  if (!newer && !gone) return null;
  const both = newer ? form.clashes(newer.fields).map((f) => f.label) : [];
  return (
    <>
      <BarNotice
        action={
          newer ? (
            <Button size="sm" variant="outline" onPress={() => ask(true)}>
              See what changed
            </Button>
          ) : trashed ? (
            <RestoreButton entry={trashed} />
          ) : undefined
        }
      >
        {newer ? (
          <>
            {news(newer, noun)}
            {/* Or all of it is said again after every minute. */}
            <span aria-live="off">{newer.changed && ` ${relativeTime(newer.changed.at)}`}</span>. {also}
          </>
        ) : trashed ? (
          `This ${noun} is in the trash bin. Restore it to save your edits.`
        ) : (
          `This ${noun} has been deleted, so your edits cannot be saved.`
        )}
      </BarNotice>
      {newer && isAsking && (
        <ChangesDialog
          path={`${path}/changes`}
          version={newer.version}
          since={form.saved}
          title={news(newer, noun)}
          note={
            arriving
              ? `Waiting for ${arriving} to arrive…`
              : !form.dirty
              ? "You see the page as it was before. Look at what is new before you decide."
              : both.length > 0
              ? `You have also changed ${andList(both)}. If you keep your edits, they win where both of you changed the same thing, and the other version stays in the history.`
              : "None of this touches your edits. If you keep them, these changes come in as well."
          }
          same="Its content is the same again."
          onClose={() => ask(false)}
          actions={() =>
            form.dirty ? (
              <>
                <Button variant="danger-soft" onPress={() => answer(false)}>
                  Discard my edits
                </Button>
                <Button
                  isDisabled={!!arriving} // it would not be among the edits
                  onPress={() => {
                    answer(true);
                    toast("ok", "Your edits are kept, and not saved yet");
                  }}
                >
                  Keep my edits
                </Button>
              </>
            ) : (
              <Button onPress={() => answer(false)}>Show the new version</Button>
            )
          }
        />
      )}
    </>
  );
}
