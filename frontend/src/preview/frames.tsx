// The frames that show the page: the next version loads behind the one before.

import { type CSSProperties, type RefObject, useEffect, useLayoutEffect, useRef, useState } from "react";
import { useLatest } from "../hooks";
import { type Kept, LIMIT, RETRY } from "./keeper";
import { prepare, stayHere, takePlace, wasClicked } from "./page";
import { toast } from "../toast";

const PATIENCE = 2500; // until a page is shown that still waits for some of its pictures

// A front end can say with this message that it fetches the page again by itself, and gets it back
// whenever there is something new. Then nothing has to load again.
const SIGNAL = "gotail:preview";

export type FramesProps = { kept?: Kept; title: string; onEscape: () => void; onState: (state: { isLoading: boolean; problem: string }) => void };

// Frame is a version of the page that is being loaded, or shown.
type Frame = Kept & { id: number; src: string };

// documentOf is the page in a frame. There is none from another origin, and none when the browser
// shows an error of its own.
const documentOf = (frame?: HTMLIFrameElement) => frame?.contentDocument ?? undefined;

const isOurs = ({ url }: Frame) => new URL(url).origin === location.origin;

// Frames has the next version of the page load behind the one that is shown, and then takes its
// place at the same height. So nothing flickers.
export function Frames({ kept, title, hasScrollbar, style, onEscape, onState }: FramesProps & { hasScrollbar: boolean; style: CSSProperties }) {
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
  const latest = useLatest(onEscape);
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
    stayHere(page, { onEscape: () => latest.current(), onSubmit: () => toast("ok", "Nothing was sent: this is only a preview.") });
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
