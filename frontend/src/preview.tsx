// The page as visitors would see it, beside its form. The server keeps what is in the form for a
// look at it, and changes no page.

import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type RefObject } from "react";
import { createPortal } from "react-dom";
import { ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { api, ApiError, sendOnLeaving, SIGNED_IN } from "./api";
import type { FormState } from "./formstate";
import { reasonOf, useLatest } from "./hooks";
import { CloseIcon, DesktopIcon, ExternalLinkIcon, LinkIcon, PhoneIcon, TabletIcon } from "./icons";
import { prepare, stayHere, takePlace, wasClicked } from "./previewpage";
import { useToast } from "./toast";
import { IconAction, SidePanelSlotContext } from "./ui";

// In ms.
const PAUSE = 400; // without a key, so that drawing the page never gets in the way of typing
const COMPOSING = 2000; // the same in the middle of a word, for example a Japanese one
const PATIENCE = 2500; // until a page is shown that still waits for some of its pictures
const LATE = 3000; // until the panel says that it is behind
const RETRY = 5000;
const LIMIT = 15_000; // for an answer
const NO_ANSWER = "The server does not answer.";

const SIZES = {
  phone: { label: "Phone", width: 390, icon: <PhoneIcon />, panel: "w-[27rem]", frame: "rounded-[1.75rem]" },
  tablet: { label: "Tablet", width: 820, icon: <TabletIcon />, panel: "w-[min(42vw,calc(100vw-48rem))]", frame: "rounded-2xl" },
  desktop: { label: "Desktop", width: 1280, icon: <DesktopIcon />, panel: "w-[min(46vw,calc(100vw-48rem))]", frame: "rounded-lg" },
};
type Size = keyof typeof SIZES;

type Values = Record<string, string>;
const isSame = (a: Values, b: Values) => Object.keys(a).every((name) => a[name] === b[name]);

type Kept = { url: string; n: number }; // n counts the versions of the page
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
        if (!(err instanceof ApiError) || err.status >= 500) wait(RETRY);
      } finally {
        isSending = false;
      }
    };
    const compose = (e: Event) => {
      isComposing = e.type === "compositionstart";
      if (!isComposing) wait();
    };
    const again = () => wait();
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
const SIZE = "gotail.preview.size";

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

// useLate is true once isOn has lasted for a while.
function useLate(isOn: boolean) {
  const [isLate, setLate] = useState(false);
  useEffect(() => {
    if (!isOn) return setLate(false);
    const timer = setTimeout(() => setLate(true), LATE);
    return () => clearTimeout(timer);
  }, [isOn]);
  return isLate;
}

export function PreviewPanel({ preview, title, readOnly }: { preview: Preview; title: string; readOnly: boolean }) {
  const { keeper, isBeside, slides, show } = preview;
  const slot = useContext(SidePanelSlotContext);
  const { kept, problem: refused, isWaiting } = useSyncExternalStore(keeper.watch, () => keeper.state);
  const [frames, setFrames] = useState({ isLoading: false, problem: "" });
  const problem = refused || frames.problem;
  const isBehind = useLate(isWaiting || frames.isLoading) || !!problem;
  const [size, setSize] = useState<Size>(() => {
    const last = localStorage.getItem(SIZE);
    return last && last in SIZES ? (last as Size) : "phone";
  });
  const panel = useRef<HTMLElement>(null);
  const toast = useToast();
  const close = () => show(false);

  // Over the form it has the screen for itself.
  useEffect(() => {
    if (isBeside || !slot) return;
    const others = [...slot.parentElement!.children].filter((part) => part !== slot) as HTMLElement[];
    const before = document.activeElement as HTMLElement | null;
    for (const part of others) part.inert = true;
    panel.current?.focus();
    return () => {
      for (const part of others) part.inert = false;
      before?.focus({ preventScroll: true });
    };
  }, [isBeside, slot]);

  // The link may have ended meanwhile, after a day or because somebody has published the page. So
  // both of these ask for it.
  const refuse = (err: unknown) => {
    if (err instanceof ApiError && err.status === 401) return; // SignInAgain asks
    toast("err", `There is no link: ${reasonOf(err, NO_ANSWER)}`);
  };
  async function copy() {
    const link = keeper.keep("share");
    try {
      // Safari allows it only while the click is being answered, but it waits for the text.
      const text = link.then((url) => new Blob([url], { type: "text/plain" }));
      text.catch(() => {}); // refuse says it below
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": text })]);
      toast("ok", "Link copied. It works for a day, and longer while you go on writing. Publishing the page ends it.");
    } catch {
      const url = await link.catch(refuse);
      if (url) window.prompt("Copy this link:", url); // without HTTPS there is no clipboard
    }
  }
  function openTab() {
    const tab = window.open("", "_blank"); // at once, or the browser takes it for an advertisement
    if (!tab) return;
    tab.opener = null;
    keeper.keep("open").then(
      (url) => tab.location.replace(url),
      (err) => {
        tab.close();
        refuse(err);
      }
    );
  }

  if (!slot) return null;
  return createPortal(
    <>
      {!isBeside && <div className="fixed inset-0 z-40 bg-backdrop" onClick={close} aria-hidden="true" />}
      <aside
        ref={panel}
        tabIndex={-1}
        aria-label="Preview"
        onKeyDown={(e) => !isBeside && e.key === "Escape" && close()}
        className={`flex flex-col border-l border-separator bg-surface-secondary outline-none ${
          isBeside
            ? `sticky top-0 h-dvh shrink-0 transition-[width] duration-200 ease-out motion-reduce:transition-none ${slides ? "starting:w-0" : ""} ${SIZES[size].panel}`
            : "fixed inset-y-0 right-0 z-40 w-full max-w-[35rem] shadow-2xl"
        }`}
      >
        <div className="flex h-14 shrink-0 items-center gap-2 overflow-hidden border-b border-separator bg-surface px-3">
          <h2 className="pl-1 text-sm font-semibold">Preview</h2>
          <ToggleButtonGroup
            aria-label="Size of the screen"
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={[size]}
            onSelectionChange={([next]) => {
              localStorage.setItem(SIZE, String(next));
              setSize(next as Size);
            }}
          >
            {Object.entries(SIZES).map(([id, { label, icon }]) => (
              <ToggleButton key={id} id={id} isIconOnly aria-label={label}>
                {icon}
              </ToggleButton>
            ))}
          </ToggleButtonGroup>
          <span className="ml-auto flex min-w-0 items-center gap-1.5 text-xs text-muted" title={problem || undefined} role="status">
            {(isBehind || isBeside) && (
              <>
                <span className={`size-1.5 shrink-0 rounded-full ${isBehind ? "bg-warning" : "bg-success"}`} />
                <span className="truncate">{isBehind ? "not up to date" : readOnly ? "as it is saved" : "as you type"}</span>
              </>
            )}
          </span>
          <span className="flex shrink-0 items-center">
            <IconAction label="Copy link" hint="to show the page to somebody without an account" icon={<LinkIcon />} isDisabled={!kept} onPress={() => void copy()} />
            <IconAction label="Open in a new tab" icon={<ExternalLinkIcon />} isDisabled={!kept} onPress={openTab} />
            <IconAction label="Close the preview" icon={<CloseIcon />} onPress={close} />
          </span>
        </div>
        <Stage kept={kept} size={size} title={title} onState={setFrames} onEscape={() => !isBeside && close()} />
      </aside>
    </>,
    slot
  );
}

type FramesProps = { kept?: Kept; title: string; onEscape: () => void; onState: (state: { isLoading: boolean; problem: string }) => void };

// Stage shows the page at the width of a phone, a tablet or a desktop, and smaller when that
// does not fit.
function Stage({ size, ...frames }: FramesProps & { size: Size }) {
  const stage = useRef<HTMLDivElement>(null);
  const [room, setRoom] = useState({ width: 0, height: 0 });
  useLayoutEffect(() => {
    const measure = () => setRoom({ width: stage.current!.clientWidth, height: stage.current!.clientHeight });
    const watch = new ResizeObserver(measure);
    measure();
    watch.observe(stage.current!);
    return () => watch.disconnect();
  }, []);
  const { width, frame } = SIZES[size];
  const scale = Math.min(1, room.width / width) || 1;
  return (
    <div className="min-h-0 flex-1 overflow-hidden p-4">
      <div ref={stage} className="flex h-full justify-center">
        <div className={`relative shrink-0 overflow-hidden bg-white shadow-lg ring-1 ring-black/5 ${frame}`} style={{ width: width * scale, height: room.height }}>
          <Frames
            {...frames}
            hasScrollbar={size === "desktop"}
            style={{ width, height: room.height / scale, transform: `scale(${scale})`, transformOrigin: "0 0", colorScheme: "normal" }}
          />
        </div>
      </div>
    </div>
  );
}

// A front end can say with this message that it fetches the page again by itself, and gets it back
// whenever there is something new. Then nothing has to load again.
const SIGNAL = "gotail:preview";

// Frame is a version of the page that is being loaded, or shown.
type Frame = Kept & { id: number; src: string };

// documentOf is the page in a frame. There is none from another origin, and none when the browser
// shows an error of its own.
const documentOf = (frame?: HTMLIFrameElement) => frame?.contentDocument ?? undefined;
const isOurs = ({ url }: Frame) => new URL(url).origin === location.origin;

// Frames has the next version of the page load behind the one that is shown, and then takes its
// place at the same height. So nothing flickers.
function Frames({ kept, title, hasScrollbar, style, onEscape, onState }: FramesProps & { hasScrollbar: boolean; style: CSSProperties }) {
  const [shown, setShown] = useState<Frame>();
  const [next, setNext] = useState<Frame>();
  const [problem, setProblem] = useState("");
  const [failed, setFailed] = useState(0);
  const frames = useRef(new Map<number, HTMLIFrameElement>());
  const count = useRef(0);
  const listens = useRef(0); // the frame that has sent the signal
  const left = useRef({ n: 0, times: 0 }); // how often a version has led to another page
  const handled = useRef(new WeakSet<Document>());
  const hadFocus = useRef(false);
  const entered = useRef<Element>(undefined); // the frame that somebody went into
  const toast = useToast();
  const latest = useLatest({ onEscape, toast });
  const frameOf = (one?: Frame) => one && frames.current.get(one.id);

  function load(one: Kept) {
    const src = new URL(one.url);
    src.searchParams.set("v", String(Date.now())); // a service worker of the site may keep what it knows
    setNext({ ...one, id: ++count.current, src: src.href });
  }

  useEffect(() => {
    if (!kept || next || kept.n === shown?.n) return;
    const here = frameOf(shown)?.contentWindow;
    if (here && listens.current === shown!.id && kept.url === shown!.url) {
      here.postMessage(SIGNAL, new URL(kept.url).origin);
      setShown({ ...shown!, n: kept.n });
    } else load(kept);
  }, [kept, next, shown]);

  useEffect(() => onState({ isLoading: !!next, problem }), [next, problem]);

  useEffect(() => {
    const hear = (e: MessageEvent) => {
      if (e.data !== SIGNAL) return;
      for (const [id, frame] of frames.current) if (frame.contentWindow === e.source) listens.current = id;
    };
    window.addEventListener("message", hear);
    return () => window.removeEventListener("message", hear);
  }, []);

  const handle = (one: Frame) => {
    const page = documentOf(frameOf(one));
    if (!page || handled.current.has(page)) return;
    handled.current.add(page);
    stayHere(page, { onEscape: () => latest.current.onEscape(), onSubmit: () => latest.current.toast("ok", "Nothing was sent: this is only a preview.") });
  };

  function arrive() {
    const to = frameOf(next);
    if (!next || !to) return;
    const page = documentOf(to);
    if (!page && isOurs(next)) {
      setFailed(next.id);
      return setProblem("The page could not be loaded.");
    }
    setProblem("");
    const from = frameOf(shown);
    const before = documentOf(from);
    if (before && page) takePlace(before, page);
    handle(next);
    hadFocus.current = !!from && document.activeElement === from;
    setShown(next);
    setNext(undefined);
  }
  const arrives = useLatest(arrive);

  useEffect(() => {
    if (!next) return;
    const timer = setInterval(() => {
      const page = documentOf(frameOf(next));
      if (page ? page.URL !== "about:blank" : !isOurs(next)) arrives.current(); // the server has answered
    }, PATIENCE);
    const again = setTimeout(() => {
      setProblem("The page does not come.");
      setNext(undefined); // so the newest version is loaded
    }, LIMIT);
    return () => [timer, again].forEach(clearTimeout);
  }, [next]);
  useEffect(() => {
    if (!next || failed !== next.id) return;
    const again = setTimeout(() => setNext(undefined), RETRY);
    return () => clearTimeout(again);
  }, [failed, next]);

  // The page that is shown has loaded something else: a script has led to another page, which may
  // not be shown here, or it was just loaded again.
  function wander(one: Frame) {
    if (!isOurs(one)) return;
    if (documentOf(frameOf(one))?.URL.split("#")[0] === one.src) return handle(one);
    left.current = { n: one.n, times: left.current.n === one.n ? left.current.times + 1 : 1 };
    if (left.current.times > 2) setProblem("This page leads to another one.");
    else if (!next) load(one);
  }

  useKeyboardGuard(frames.current, entered, !!next);

  // Not before it is drawn: what is hidden cannot have the focus.
  useLayoutEffect(() => {
    if (!hadFocus.current) return;
    hadFocus.current = false;
    entered.current = frameOf(shown);
    frameOf(shown)?.focus();
  }, [shown]);

  // Phones and tablets have no bar at the side, which would take away some of the width.
  useEffect(() => {
    const page = documentOf(frameOf(shown));
    if (page) page.documentElement.style.scrollbarWidth = hasScrollbar ? "" : "none";
  }, [shown, hasScrollbar]);

  return [shown, next].map(
    (one) =>
      one && (
        <iframe
          key={one.id}
          ref={(frame) => {
            if (!frame) return void frames.current.delete(one.id);
            frames.current.set(one.id, frame);
            const page = documentOf(frame);
            if (page) prepare(page);
          }}
          src={one.src}
          title={one === shown || !shown ? `Preview of ${title}` : undefined}
          aria-hidden={one !== shown && !!shown}
          inert={one !== shown}
          onLoad={() => (one === next ? arrive() : wander(one))}
          // Without allow-top-navigation: some pages do not want to be in a frame, and would leave the admin.
          sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox allow-downloads"
          allowFullScreen
          className={`absolute top-0 left-0 max-w-none border-0 bg-white ${one === shown || !shown ? "" : "invisible"}`}
          style={style}
        />
      )
  );
}

const canHover = window.matchMedia("(hover: hover)");

// useKeyboardGuard gives the focus back to the form when a page takes it all the same, for example
// with a dialog that it opens: somebody is typing there. entered is the frame that somebody went
// into, with a click or with Tab.
function useKeyboardGuard(frames: Map<number, HTMLIFrameElement>, entered: RefObject<Element | undefined>, isLoading: boolean) {
  const loaded = useRef(0);
  if (isLoading) loaded.current = Infinity;
  else if (loaded.current === Infinity) loaded.current = performance.now();
  useEffect(() => {
    let last = document.activeElement as HTMLElement | null;
    let pressed = -Infinity;
    let tabbed = -Infinity;
    const note = (e: FocusEvent) => {
      if (e.target instanceof HTMLIFrameElement) return;
      last = e.target as HTMLElement;
      entered.current = undefined;
    };
    const press = (e: KeyboardEvent) => {
      pressed = e.timeStamp;
      if (e.key === "Tab") tabbed = pressed;
    };
    // Nobody tells about a click into a page from another origin.
    const seemsClicked = (frame: Element) =>
      performance.now() - loaded.current > 1000 && (!canHover.matches || (frame.matches(":hover") && performance.now() - pressed > 2000));
    const lose = (e: FocusEvent) => {
      const { timeStamp } = e;
      setTimeout(() => {
        const frame = document.activeElement;
        if (!(frame instanceof HTMLIFrameElement) || ![...frames.values()].includes(frame) || frame === entered.current) return;
        const page = documentOf(frame);
        if (timeStamp - tabbed < 200 || (page ? wasClicked(page) : seemsClicked(frame))) entered.current = frame;
        else if (last?.isConnected && last !== document.body) last.focus({ preventScroll: true });
        else frame.blur();
      });
    };
    document.addEventListener("focusin", note);
    window.addEventListener("keydown", press, true);
    window.addEventListener("blur", lose);
    return () => {
      document.removeEventListener("focusin", note);
      window.removeEventListener("keydown", press, true);
      window.removeEventListener("blur", lose);
    };
  }, [frames, entered]);
}
