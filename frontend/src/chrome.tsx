// The admin's frame: the sidebar, the content column and the slot for the action bar.

import { useEffect, useState, type CSSProperties, type ReactNode } from "react";
import { Link, useLocation } from "react-router-dom";

import { ExtensionIcon, useRegistry, useScreenWatch } from "./extensions";
import { Button } from "@heroui/react";
import { PERM, useAuth, useCan, type User } from "./auth";
import { mark, name as brandName } from "./brand";
import { initials } from "./format";
import { useLastList } from "./hooks";
import { useSettingTypes, useSnippetTypes } from "./blocks/chooserdata";
import { typeIcon } from "./cards";
import { Opening } from "./opening";
import { useReviews } from "./review";
import { ActionBarSlotContext, Named, SidePanelSlotContext } from "./ui";
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  CloseIcon,
  FileIcon,
  ImageIcon,
  MenuIcon,
  PagesIcon,
  SettingsIcon,
  SnippetIcon,
  UsersIcon,
} from "./icons";
import { SearchButton } from "./search";
import { SignInAgain } from "./sign-in-again";

// An item without perm is always shown.
type NavItem = { to: string; label: string; icon: ReactNode; perm?: string; badge?: number };

const isActive = (pathname: string, to: string) => pathname === to || pathname.startsWith(to + "/");

function NavLink({ item, active, narrow, onNavigate }: { item: NavItem; active: boolean; narrow: boolean; onNavigate: () => void }) {
  return (
    <Named name={item.label} narrow={narrow}>
      <Link
        to={item.to}
        onClick={onNavigate}
        aria-current={active ? "page" : undefined}
        className={`relative flex h-9 items-center gap-2.5 rounded-lg px-3 text-sm transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
          active ? "bg-accent font-medium text-accent-foreground" : "text-zinc-300 hover:bg-white/10 hover:text-white"
        }`}
      >
        <span className={`grid min-w-4 place-items-center ${active ? "" : "opacity-80"}`}>{item.icon || (narrow && item.label.slice(0, 1))}</span>
        <span className={narrow ? "sr-only" : "truncate"}>{item.label}</span>
        {!!item.badge && (
          <span title="Pages that need you" className={`rounded-full bg-warning text-center text-[11px] leading-4 font-bold text-warning-foreground ${narrow ? "absolute top-0.5 right-0.5 min-w-4" : "ml-auto min-w-5 px-1.5 py-0.5"}`}>
            {item.badge}
          </span>
        )}
      </Link>
    </Named>
  );
}

function NavGroup({ title, narrow, children }: { title: string; narrow: boolean; children: ReactNode }) {
  return (
    <div className={`space-y-0.5 ${narrow ? "mt-2 border-t border-white/10 pt-2" : ""}`}>
      {!narrow && <p className="px-3 pt-4 pb-1 text-[11px] font-semibold tracking-wider text-zinc-400 uppercase">{title}</p>}
      {children}
    </div>
  );
}

function AccountCard({ user, narrow, onNavigate }: { user: User; narrow: boolean; onNavigate: () => void }) {
  const name = [user.first_name, user.last_name].filter(Boolean).join(" ");
  const group = user.role || (user.is_superuser ? "Superuser" : "No group");
  return (
    <Named name="Your profile" narrow={narrow}>
      <Link
        to={`/users/${user.id}`}
        onClick={onNavigate}
        aria-label={narrow ? `Your profile (${user.email})` : undefined}
        title={narrow ? undefined : `Your profile (${user.email})`}
        className={`group flex items-center gap-2.5 rounded-xl transition-colors hover:bg-white/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${narrow ? "p-0.5" : "bg-white/5 p-2.5"}`}
      >
        <span
          aria-hidden="true"
          className="grid size-9 shrink-0 place-items-center rounded-full bg-white/10 text-xs font-semibold text-white ring-1 ring-white/15 ring-inset"
        >
          {initials(name || user.email)}
        </span>
        {!narrow && (
          <>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-sm font-medium text-zinc-100">{name || user.email}</span>
              <span className="block truncate text-xs text-zinc-400">{name ? user.email : group}</span>
            </span>
            <ChevronRightIcon className="size-4 shrink-0 text-zinc-500 transition-colors group-hover:text-zinc-200" />
          </>
        )}
      </Link>
    </Named>
  );
}

const NARROW = "gotail.sidebar";

// contentWidth becomes a CSS variable, because the action bar has to line up with it.
export function Shell({ children, contentWidth = "72rem" }: { children: ReactNode; contentWidth?: string }) {
  const { user, siteName, hasPages } = useAuth();
  useScreenWatch();
  useLastList();
  const loc = useLocation();
  const [navOpen, setNavOpen] = useState(false);
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem(NARROW) === "narrow");
  const narrow = collapsed && !navOpen; // on a phone it opens over the page, in full
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);
  const [sideSlot, setSideSlot] = useState<HTMLDivElement | null>(null);

  // The bar covers the end of the page: messages and what is scrolled to stay clear of it.
  useEffect(() => {
    if (!barSlot) return;
    const watch = new ResizeObserver(() => document.documentElement.style.setProperty("--action-bar", `${barSlot.offsetHeight}px`));
    watch.observe(barSlot);
    return () => watch.disconnect();
  }, [barSlot]);

  const can = useCan();
  // When a request fails, its entries are just left out.
  const snippetTypes = useSnippetTypes();
  const settingTypes = useSettingTypes();
  const reviews = useReviews();

  useEffect(() => setNavOpen(false), [loc.pathname]);
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setNavOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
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

  // Hiding an entry is a convenience: the API checks the permission itself.
  const contentItems: NavItem[] = [];
  const standard: NavItem[] = [
    { to: "/pages", label: "Pages", icon: <PagesIcon className="size-4" />, perm: PERM.pageView, badge: (reviews?.waiting.length ?? 0) + (reviews?.sent_back.length ?? 0) },
    { to: "/media", label: "Images", icon: <ImageIcon className="size-4" />, perm: PERM.mediaView },
    { to: "/documents", label: "Documents", icon: <FileIcon className="size-4" />, perm: PERM.mediaView },
  ];
  for (const t of snippetTypes) {
    if (t.direct) {
      contentItems.push({
        to: `/snippets/${t.table}`,
        label: t.display_name,
        icon: typeIcon(t.icon, <SnippetIcon className="size-4" />),
        perm: PERM.snippetView,
      });
    }
  }
  if (snippetTypes.some((t) => !t.direct)) {
    contentItems.push({ to: "/snippets", label: "Snippets", icon: <SnippetIcon className="size-4" />, perm: PERM.snippetView });
  }
  if (hasPages) contentItems.unshift(...standard);
  else contentItems.push(...standard); // there the project's own types come first

  const siteItems: NavItem[] = [{ to: "/settings", label: "Settings", icon: <SettingsIcon className="size-4" />, perm: PERM.settingsView }];
  for (const t of settingTypes) {
    if (t.direct) {
      siteItems.push({
        to: `/settings/${t.table}`,
        label: t.display_name,
        icon: typeIcon(t.icon, <SettingsIcon className="size-4" />),
        perm: PERM.settingsView,
      });
    }
  }

  const registered = useRegistry();
  for (const n of registered.nav) {
    const item: NavItem = { to: n.to, label: n.label, icon: <ExtensionIcon className="size-4" />, perm: n.perm };
    if (n.group === "site") siteItems.push(item);
    else contentItems.push(item);
  }

  const visibleContent = contentItems.filter((i) => can(i.perm));
  const visibleSite = siteItems.filter((i) => can(i.perm));
  const showTeam = can(PERM.userView);
  // The longest match, because a direct type's entry is also below /snippets or /settings.
  const active = [...visibleContent, ...visibleSite, { to: "/users" }]
    .map((i) => i.to)
    .filter((to) => isActive(loc.pathname, to))
    .sort((a, b) => b.length - a.length)[0];

  const sidebar = (
    <aside
      id="admin-sidebar"
      className={`flex shrink-0 flex-col bg-zinc-900 transition-[width] duration-200 motion-reduce:transition-none ${narrow ? "w-64 p-4 lg:w-16 lg:px-3" : "w-64 p-4"} max-lg:fixed max-lg:inset-y-0 max-lg:left-0 max-lg:z-50 max-lg:overflow-y-auto max-lg:shadow-2xl lg:sticky lg:top-0 lg:z-10 lg:h-screen ${
        // invisible also takes the closed sidebar out of the tab order.
        navOpen ? "max-lg:translate-x-0 max-lg:visible" : "max-lg:-translate-x-full max-lg:invisible"
      }`}
    >
      <button
        type="button"
        aria-label={narrow ? "Expand the sidebar" : "Collapse the sidebar"}
        aria-expanded={!narrow}
        title={narrow ? "Expand the sidebar" : "Collapse the sidebar"}
        onClick={() => {
          localStorage.setItem(NARROW, collapsed ? "wide" : "narrow");
          setCollapsed(!collapsed);
        }}
        className="absolute top-9 -right-3.5 z-40 hidden size-6 cursor-pointer place-items-center rounded-full border border-white/15 bg-zinc-800 text-zinc-300 shadow transition-opacity hover:bg-zinc-700 hover:text-white focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-accent lg:grid"
      >
        <ChevronLeftIcon className={`size-3.5 ${narrow ? "rotate-180" : ""}`} />
      </button>
      <div className={`flex items-center gap-2.5 ${narrow ? "" : "px-1"}`}>
        <Link
          to="/"
          onClick={() => setNavOpen(false)}
          aria-label="Dashboard"
          title="Dashboard"
          className="flex min-w-0 flex-1 items-center gap-3 rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <img src={mark} alt="" width={56} height={56} className={`shrink-0 object-contain ${narrow ? "size-10" : "size-14"}`} />
          <span className={narrow ? "sr-only" : "min-w-0 flex-1"}>
            <span className="block truncate text-xl leading-tight font-semibold tracking-tight text-white">{brandName}</span>
            {siteName && siteName !== brandName && (
              <span className="block truncate text-xs text-zinc-400" title={siteName}>
                {siteName}
              </span>
            )}
          </span>
        </Link>
        <Button
          size="sm"
          variant="ghost"
          aria-label="Close navigation"
          className="shrink-0 text-zinc-300 lg:hidden"
          onPress={() => setNavOpen(false)}
        >
          <CloseIcon className="size-4" />
        </Button>
      </div>

      {/* Not behind a permission: every account may search. */}
      <SearchButton narrow={narrow} onOpen={() => setNavOpen(false)} />
      <nav className="-mx-1 min-h-0 flex-1 space-y-1 overflow-y-auto px-1 [scrollbar-width:thin]" aria-label="Admin sections">
        {visibleContent.length > 0 && (
          <NavGroup title="Content" narrow={narrow}>
            {visibleContent.map((item) => (
              <NavLink
                key={item.to}
                item={item}
                active={item.to === active}
                narrow={narrow}
                onNavigate={() => setNavOpen(false)}
              />
            ))}
          </NavGroup>
        )}
        {showTeam && (
          <NavGroup title="Team" narrow={narrow}>
            <NavLink
              item={{ to: "/users", label: "Users", icon: <UsersIcon className="size-4" /> }}
              active={active === "/users"}
              narrow={narrow}
              onNavigate={() => setNavOpen(false)}
            />
          </NavGroup>
        )}
        {visibleSite.length > 0 && (
          <NavGroup title="Site" narrow={narrow}>
            {visibleSite.map((item) => (
              <NavLink
                key={item.to}
                item={item}
                active={item.to === active}
                narrow={narrow}
                onNavigate={() => setNavOpen(false)}
              />
            ))}
          </NavGroup>
        )}
      </nav>

      <div className="mt-4 border-t border-white/10 pt-3">
        {user && <AccountCard user={user} narrow={narrow} onNavigate={() => setNavOpen(false)} />}
      </div>
    </aside>
  );

  return (
    <div className="flex min-h-screen bg-background">
      <SignInAgain />
      <a
        href="#admin-main"
        className="sr-only rounded-md bg-surface px-3 py-2 text-sm shadow focus:not-sr-only focus:absolute focus:left-3 focus:top-3 focus:z-[60]"
      >
        Skip to content
      </a>

      {navOpen && (
        <div className="fixed inset-0 z-40 bg-backdrop lg:hidden" onClick={() => setNavOpen(false)} aria-hidden="true" />
      )}

      {sidebar}

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b border-separator bg-surface px-4 lg:hidden">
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
        <main
          id="admin-main"
          className="flex flex-1 flex-col"
          style={{ "--admin-content-width": contentWidth } as CSSProperties}
        >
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
