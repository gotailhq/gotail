// The form as the server has it for the preview, and the link that shows it.

import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import { api, ApiError, NO_ANSWER, sendOnLeaving, SIGNED_IN } from "../api";
import type { FormState } from "../formstate";
import { reasonOf, useLatest } from "../hooks";

// In ms.
const PAUSE = 400; // without a key, so that drawing the page never gets in the way of typing
const COMPOSING = 2000; // the same in the middle of a word, for example a Japanese one
export const RETRY = 5000;
export const LIMIT = 15_000; // for an answer

type Values = Record<string, string>;

const isSame = (a: Values, b: Values) => Object.keys(a).every((name) => a[name] === b[name]);

export type Kept = { url: string; n: number }; // n counts the versions of the page

type State = { kept?: Kept; problem: string; isWaiting: boolean };

// Keeper sends the form after every pause, and has the address that shows it. Only the panel
// listens to it: the rest of the screen must not be drawn for every pause.
class Keeper {
  state: State = { problem: "", isWaiting: false };
  private sent?: Values; // the server may have them
  private kept?: Values; // the server has them
  private last: Promise<unknown> = Promise.resolve();
  private listeners = new Set<() => void>();

  constructor(private path: string, private form: FormState) {}

  watch = (listener: () => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  private set(news: Partial<State>) {
    this.state = { ...this.state, ...news };
    for (const listener of this.listeners) listener();
  }

  // keep answers with the address. A link that is shared gets its whole life. One request comes
  // after the other: an older one that arrives later would bring back what was there before.
  async keep(click?: "share" | "open"): Promise<string> {
    const { values } = this.form;
    const answer = this.last.then(() => {
      this.sent = values;
      return api.keep<{ url: string }>(`${this.path}/preview${click === "share" ? "?share" : ""}`, values, AbortSignal.timeout(LIMIT), !!click);
    });
    this.last = answer.catch(() => {});
    const url = new URL((await answer).url, location.href).href;
    const { kept } = this.state;
    const isNew = url !== kept?.url || !this.kept || !isSame(values, this.kept);
    this.kept = values;
    this.set({ kept: isNew ? { url, n: (kept?.n ?? 0) + 1 } : kept, problem: "", isWaiting: !isSame(values, this.form.values) });
    return url;
  }

  // follow goes on until it is stopped.
  follow(): () => void {
    let timer = 0;
    let isSending = false;
    let isOver = false;
    let isComposing = false;
    const wait = (ms = isComposing ? COMPOSING : PAUSE) => {
      clearTimeout(timer);
      timer = window.setTimeout(send, ms);
    };
    const send = async (isFirst = false) => {
      if (isSending) return;
      if (!isFirst && this.kept && isSame(this.form.values, this.kept)) return this.set({ problem: "", isWaiting: false });
      isSending = true;
      this.set({ isWaiting: true });
      try {
        await this.keep();
        if (!isOver) wait(); // for what was typed meanwhile
      } catch (err) {
        if (isOver) return;
        this.set({ problem: reasonOf(err, NO_ANSWER) });
        if (!(err instanceof ApiError) || err.status < 400 || err.status >= 500) wait(RETRY);
      } finally {
        isSending = false;
      }
    };
    const compose = (e: Event) => {
      isComposing = e.type === "compositionstart";
      if (!isComposing) wait();
    };
    let { saved } = this.form;
    const again = () => {
      // The server has put what was saved into the preview, maybe over what was typed meanwhile.
      if (!isSame(saved, this.form.saved) && !isSame(this.form.values, this.form.saved)) this.kept = undefined;
      saved = this.form.saved;
      wait();
    };
    void send(true);
    const stop = this.form.observe(again);
    window.addEventListener(SIGNED_IN, again);
    for (const type of ["compositionstart", "compositionend"]) document.addEventListener(type, compose);
    return () => {
      isOver = true;
      clearTimeout(timer);
      stop();
      window.removeEventListener(SIGNED_IN, again);
      for (const type of ["compositionstart", "compositionend"]) document.removeEventListener(type, compose);
    };
  }

  // forget takes edits that were thrown away out of the link: it goes back to the version that the
  // form began with.
  forget(version = "", isClosing = false) {
    const send = () => {
      if (this.sent && !isSame(this.sent, this.form.saved)) sendOnLeaving("PUT", `${this.path}/preview?version=${version}`, {});
    };
    if (isClosing) send();
    else void this.last.then(send);
  }
}

const IS_OPEN = "gotail.preview";

// Where there is no room beside the form, the panel lies over it.
const beside = window.matchMedia("(min-width: 80rem)");

const watchBeside = (listener: () => void) => {
  beside.addEventListener("change", listener);
  return () => beside.removeEventListener("change", listener);
};

export type Preview = {
  keeper: Keeper;
  isOpen: boolean;
  isBeside: boolean;
  slides: boolean; // it was opened with a click, and not together with the screen
  show: (open: boolean) => void;
};

// usePreview is for the screen with the form. The panel stays open from one page to the next,
// but only beside the form: over it, it would be in the way. state is of the page: a link ends
// when it is published, so there has to be another one.
export function usePreview(path: string, form: FormState, state: string, data?: { preview: boolean; version: string }): Preview {
  const isBeside = useSyncExternalStore(watchBeside, () => beside.matches);
  const [staysOpen, setStaysOpen] = useState(() => localStorage.getItem(IS_OPEN) === "open");
  const [isOver, setOver] = useState(false);
  const [slides, setSlides] = useState(false);
  const isOpen = !!data?.preview && (isBeside ? staysOpen : isOver);
  const keeper = useMemo(() => new Keeper(path, form), [path, form]);
  const version = useLatest(data?.version);

  useEffect(() => {
    if (isBeside) setOver(false);
  }, [isBeside]);

  // From then on the link follows the form, also when the panel is closed again: somebody may have it.
  const [isOn, setOn] = useState(isOpen);
  if (isOpen && !isOn) setOn(true);
  useEffect(() => (isOn ? keeper.follow() : undefined), [isOn, keeper, state]);

  useEffect(() => {
    const close = () => keeper.forget(version.current, true);
    window.addEventListener("pagehide", close);
    return () => {
      window.removeEventListener("pagehide", close);
      keeper.forget(version.current);
    };
  }, [keeper]);

  return {
    keeper,
    isOpen,
    isBeside,
    slides,
    show: (open) => {
      setSlides(true);
      setOver(open && !isBeside);
      if (!isBeside) return;
      localStorage.setItem(IS_OPEN, open ? "open" : "closed");
      setStaysOpen(open);
    },
  };
}
