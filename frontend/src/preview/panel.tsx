// The page as visitors would see it, beside its form.

import { useContext, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { ToggleButton, ToggleButtonGroup } from "@heroui/react";
import { createPortal } from "react-dom";
import { ApiError, NO_ANSWER } from "../api";
import { IconAction } from "../buttons";
import { SidePanelSlotContext } from "../form-layout";
import { reasonOf } from "../hooks";
import { CloseIcon, DesktopIcon, ExternalLinkIcon, LinkIcon, PhoneIcon, TabletIcon } from "../icons";
import { Frames, type FramesProps } from "./frames";
import type { Preview } from "./keeper";
import { toast } from "../toast";

const LATE = 3000; // until the panel says that it is behind

const SIZES = {
  phone: { label: "Phone", width: 390, icon: <PhoneIcon />, panel: "w-[27rem]", frame: "rounded-[1.75rem]" },
  tablet: { label: "Tablet", width: 820, icon: <TabletIcon />, panel: "w-[min(42vw,calc(100vw-48rem))]", frame: "rounded-2xl" },
  desktop: { label: "Desktop", width: 1280, icon: <DesktopIcon />, panel: "w-[min(46vw,calc(100vw-48rem))]", frame: "rounded-lg" },
};

type Size = keyof typeof SIZES;

const SIZE = "gotail.preview.size";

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
