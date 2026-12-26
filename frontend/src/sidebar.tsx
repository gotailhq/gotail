// The sidebar: where to go in the admin, the search, and the account.

import { useRef, useState, type ReactNode } from "react";
import { Link, useLocation } from "react-router-dom";
import { Button } from "@heroui/react";
import { PERM, useAuth, useCan, type User } from "./auth";
import { useSettingTypes, useSnippetTypes } from "./blocks/chooserdata";
import { mark, name as brandName } from "./brand";
import { Named } from "./buttons";
import { typeIcon } from "./cards";
import { useRegistry } from "./extensions";
import { initials } from "./format";
import { ChevronLeftIcon, ChevronRightIcon, CloseIcon, ExtensionIcon, FileIcon, ImageIcon, PagesIcon, SettingsIcon, SnippetIcon, UsersIcon } from "./icons";
import { useScreenForItself } from "./keyboard";
import { useReviews } from "./review";
import { SearchButton } from "./search";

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
            <span className="sr-only">, </span>
            {item.badge}
            <span className="sr-only"> waiting for you</span>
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

// Sidebar lies over the page on a phone, where isOpen shows it.
export function Sidebar({ isOpen, onClose }: { isOpen: boolean; onClose: () => void }) {
  const { user, siteName, hasPages } = useAuth();
  const { pathname } = useLocation();
  const [collapsed, setCollapsed] = useState(() => localStorage.getItem(NARROW) === "narrow");
  const narrow = collapsed && !isOpen; // on a phone it opens over the page, in full
  const can = useCan();
  const part = useRef<HTMLElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  useScreenForItself(isOpen, () => part.current!, () => close.current);
  // When a request fails, its entries are just left out.
  const snippetTypes = useSnippetTypes();
  const settingTypes = useSettingTypes();
  const reviews = useReviews();

  // Hiding an entry is a convenience: the API checks the permission itself.
  const standard: NavItem[] = [
    { to: "/pages", label: "Pages", icon: <PagesIcon />, perm: PERM.pageView, badge: (reviews?.waiting.length ?? 0) + (reviews?.sent_back.length ?? 0) },
    { to: "/media", label: "Images", icon: <ImageIcon />, perm: PERM.mediaView },
    { to: "/documents", label: "Documents", icon: <FileIcon />, perm: PERM.mediaView },
  ];
  const own = snippetTypes.filter((t) => t.direct).map((t): NavItem => ({ to: `/snippets/${t.table}`, label: t.display_name, icon: typeIcon(t.icon, <SnippetIcon />), perm: PERM.snippetView }));
  if (snippetTypes.length > own.length) own.push({ to: "/snippets", label: "Snippets", icon: <SnippetIcon />, perm: PERM.snippetView });
  const settings = settingTypes.filter((t) => t.direct).map((t): NavItem => ({ to: `/settings/${t.table}`, label: t.display_name, icon: typeIcon(t.icon, <SettingsIcon />), perm: PERM.settingsView }));
  const registered = useRegistry().nav;
  const added = (group: "content" | "site") =>
    registered.filter((n) => (n.group === "site" ? "site" : "content") === group).map((n): NavItem => ({ to: n.to, label: n.label, icon: <ExtensionIcon />, perm: n.perm }));

  const all: { title: string; items: NavItem[] }[] = [
    // Without pages, the project's own types come first.
    { title: "Content", items: [...(hasPages ? [...standard, ...own] : [...own, ...standard]), ...added("content")] },
    { title: "Team", items: [{ to: "/users", label: "Users", icon: <UsersIcon />, perm: PERM.userView }] },
    { title: "Site", items: [{ to: "/settings", label: "Settings", icon: <SettingsIcon />, perm: PERM.settingsView }, ...settings, ...added("site")] },
  ];
  const groups = all.map(({ title, items }) => ({ title, items: items.filter((i) => can(i.perm)) })).filter(({ items }) => items.length > 0);
  // The longest match, because a direct type's entry is also below /snippets or /settings.
  const active = groups
    .flatMap(({ items }) => items.map((i) => i.to))
    .filter((to) => isActive(pathname, to))
    .sort((a, b) => b.length - a.length)[0];

  return (
    <aside
      ref={part}
      id="admin-sidebar"
      className={`flex shrink-0 flex-col bg-zinc-900 transition-[width] duration-200 motion-reduce:transition-none ${narrow ? "w-64 p-4 lg:w-16 lg:px-3" : "w-64 p-4"} max-lg:fixed max-lg:inset-y-0 max-lg:left-0 max-lg:z-50 max-lg:overflow-y-auto max-lg:shadow-2xl lg:sticky lg:top-0 lg:z-10 lg:h-screen ${
        // invisible also takes the closed sidebar out of the tab order.
        isOpen ? "max-lg:translate-x-0 max-lg:visible" : "max-lg:-translate-x-full max-lg:invisible"
      }`}
    >
      <button
        type="button"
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
          onClick={onClose}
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
          ref={close}
          size="sm"
          variant="ghost"
          aria-label="Close navigation"
          className="shrink-0 text-zinc-300 lg:hidden"
          onPress={onClose}
        >
          <CloseIcon className="size-4" />
        </Button>
      </div>

      {/* Not behind a permission: every account may search. */}
      <SearchButton narrow={narrow} onOpen={onClose} />
      <nav className="-mx-1 min-h-0 flex-1 max-lg:low:flex-none space-y-1 overflow-y-auto px-1 [scrollbar-width:thin]" aria-label="Admin sections">
        {groups.map(({ title, items }) => (
          <NavGroup key={title} title={title} narrow={narrow}>
            {items.map((item) => (
              <NavLink key={item.to} item={item} active={item.to === active} narrow={narrow} onNavigate={onClose} />
            ))}
          </NavGroup>
        ))}
      </nav>

      <div className="mt-4 border-t border-white/10 pt-3">
        {user && <AccountCard user={user} narrow={narrow} onNavigate={onClose} />}
      </div>
    </aside>
  );
}
