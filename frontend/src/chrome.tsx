// The admin's frame: the sidebar, the content column and the slot for the action bar.

import { useEffect, useRef, useState, type ReactNode } from "react";
import { useLandmark } from "react-aria";
import { ScrollRestoration, useLocation, type Location } from "react-router-dom";
import { Button } from "@heroui/react";
import { useIsFetching } from "@tanstack/react-query";
import { useAuth } from "./auth";
import { mark, name as brandName } from "./brand";
import { NameAtKeyboard } from "./buttons";
import { useScreenWatch } from "./extension-hosts";
import { ActionBarSlotContext, SidePanelSlotContext } from "./form-layout";
import { useLate } from "./hooks";
import { MenuIcon } from "./icons";
import { toTitle, useKeyboardPlace } from "./keyboard";
import { useLastList } from "./list-address";
import { Opening } from "./opening";
import { Sidebar } from "./sidebar";
import { SignInAgain } from "./sign-in-again";

// Every address that is typed has the key "default", and would open as far down as the one before it.
const scrollKey = ({ key, pathname, search }: Location) => (key === "default" ? pathname + search : key);

// Loading says what the grey bars show to others: that a screen takes long. Its title says that it is there.
function Loading() {
  const isLong = useLate(useIsFetching({ predicate: ({ state }) => state.status === "pending" }) > 0, 1000);
  const wasLong = useRef(false);
  const [said, say] = useState("");
  useEffect(() => {
    if (isLong) say("Loading…");
    else if (wasLong.current) say(document.querySelector("#admin-main h1")?.textContent ?? "");
    wasLong.current = isLong;
  }, [isLong]);
  return (
    <p role="status" className="sr-only">
      {said}
    </p>
  );
}

const beginMain = () => toTitle();

export function Shell({ children }: { children: ReactNode }) {
  const { siteName } = useAuth();
  useScreenWatch();
  useLastList();
  useKeyboardPlace();
  const loc = useLocation();
  const main = useRef<HTMLElement>(null);
  useLandmark({ role: "main", focus: beginMain }, main);
  const [navOpen, setNavOpen] = useState(false);
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);
  const [sideSlot, setSideSlot] = useState<HTMLDivElement | null>(null);

  // The bar covers the end of the page: messages and what is scrolled to stay clear of it.
  useEffect(() => {
    if (!barSlot) return;
    const watch = new ResizeObserver(() => document.documentElement.style.setProperty("--action-bar", `${barSlot.offsetHeight}px`));
    watch.observe(barSlot);
    return () => watch.disconnect();
  }, [barSlot]);

  useEffect(() => setNavOpen(false), [loc.pathname]);
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault(); // the screen below does nothing then, and hears it after this
      setNavOpen(false);
    };
    const wide = matchMedia("(min-width: 64rem)"); // there it lies beside the others
    const close = () => setNavOpen(false);
    window.addEventListener("keydown", onKey, true);
    wide.addEventListener("change", close);
    return () => {
      window.removeEventListener("keydown", onKey, true);
      wide.removeEventListener("change", close);
    };
  }, [navOpen]);

  // Ctrl/Cmd+S must not open the browser's save dialog. A form screen saves with its own
  // listener; on the list screens a field saves on blur, so the focused one is blurred.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "s") return;
      e.preventDefault();
      if (document.querySelector(".action-bar")) return; // a form screen owns it
      const el = document.activeElement as HTMLElement | null;
      if (el && ["INPUT", "TEXTAREA", "SELECT"].includes(el.tagName)) el.blur();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  return (
    <div className="flex min-h-screen bg-background">
      <SignInAgain />
      <NameAtKeyboard />
      <ScrollRestoration getKey={scrollKey} />
      <Loading />
      <div className="sr-only rounded-md bg-surface text-sm shadow focus-within:not-sr-only focus-within:absolute focus-within:top-3 focus-within:left-3 focus-within:z-[60]">
        <a
          href="#admin-main"
          aria-describedby="admin-keys"
          onClick={(e) => {
            e.preventDefault(); // it is no address of the admin
            toTitle();
          }}
          className="m-1 inline-block rounded-sm px-2 py-1 focus-visible:outline-2 focus-visible:outline-focus"
        >
          Skip to content
        </a>
        <span id="admin-keys" aria-hidden="true" className="pr-3 pl-1 text-muted">
          F6 goes to the next part of the screen, Ctrl/⌘+S saves.
        </span>
      </div>

      {navOpen && (
        <div className="fixed inset-0 z-40 bg-backdrop lg:hidden" onClick={() => setNavOpen(false)} aria-hidden="true" />
      )}

      <Sidebar isOpen={navOpen} onClose={() => setNavOpen(false)} />

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 low:static flex h-14 items-center gap-3 border-b border-separator bg-surface px-4 lg:hidden">
          <Button
            size="sm"
            variant="ghost"
            aria-label="Open navigation"
            aria-expanded={navOpen}
            aria-controls="admin-sidebar"
            onPress={() => setNavOpen(true)}
          >
            <MenuIcon className="size-5" />
          </Button>
          <span className="flex items-center gap-2 font-semibold">
            <img src={mark} alt="" width={32} height={32} className="size-8 object-contain" />
            {brandName}
          </span>
          {siteName && siteName !== brandName && <span className="truncate text-sm text-muted">{siteName}</span>}
        </header>

        {/* The content column takes the free space, so the bar's slot below it sits on the
            bottom edge. No padding here: the bar is full width. */}
        <main ref={main} id="admin-main" className="flex flex-1 flex-col">
          <ActionBarSlotContext.Provider value={barSlot}>
            <div className="mx-auto flex w-full max-w-[var(--admin-content-width)] flex-1 flex-col px-4 py-6 sm:px-6 lg:px-8">
              <SidePanelSlotContext.Provider value={sideSlot}>
                <Opening>{children}</Opening>
              </SidePanelSlotContext.Provider>
            </div>
            {/* FormActionBar fills this; it is hidden while empty. */}
            <div ref={setBarSlot} className="sticky bottom-0 z-20 empty:hidden" />
          </ActionBarSlotContext.Provider>
        </main>
      </div>
      {/* PreviewPanel fills this. */}
      <div ref={setSideSlot} className="contents" />
    </div>
  );
}
