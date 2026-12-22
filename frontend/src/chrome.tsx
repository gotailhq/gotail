// The admin's frame: the sidebar, the content column and the slot for the action bar.

import { useEffect, useState, type CSSProperties, type ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";

import { ExtensionIcon, useRegistry, useScreenWatch } from "./extensions";
import { Button } from "@heroui/react";
import { hasPermission, logout, PERM, useAuth, type User } from "./auth";
import { mark } from "./brand";
import { initials } from "./format";
import { useSnippetTypes } from "./blocks/chooserdata";
import { useApiQuery } from "./query";
import { ActionBarSlotContext } from "./ui";
import {
  CloseIcon,
  FileIcon,
  ImageIcon,
  LogoutIcon,
  MenuIcon,
  PagesIcon,
  SettingsIcon,
  SnippetIcon,
  UsersIcon,
} from "./icons";
import { SearchButton } from "./search";

// An item without perm is always shown.
type NavItem = { to: string; label: string; icon: ReactNode; perm?: string };

// direct gives a setting type its own entry in the Site group.
type SettingType = { table: string; display_name: string; icon: string | null; direct: boolean };

// null is the section's default icon, "" is none, and a URL is an image.
function typeIcon(icon: string | null, fallback: ReactNode): ReactNode {
  if (icon === null) return fallback;
  if (icon) return <img src={icon} alt="" className="size-4 shrink-0" />;
  return null;
}

function isActive(pathname: string, to: string) {
  if (to === "/") return pathname === "/";
  return pathname === to || pathname.startsWith(to + "/");
}

function NavLink({ item, active, onNavigate }: { item: NavItem; active: boolean; onNavigate: () => void }) {
  return (
    <Link
      to={item.to}
      onClick={onNavigate}
      aria-current={active ? "page" : undefined}
      className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
        active ? "bg-accent font-medium text-accent-foreground" : "text-zinc-300 hover:bg-white/10 hover:text-white"
      }`}
    >
      <span className={active ? "shrink-0" : "shrink-0 opacity-80"}>{item.icon}</span>
      <span className="truncate">{item.label}</span>
    </Link>
  );
}

function NavGroup({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <div className="space-y-0.5">
      {title && <p className="px-3 pb-1 pt-4 text-[11px] font-semibold uppercase tracking-wider text-zinc-500">{title}</p>}
      {children}
    </div>
  );
}

function AccountRow({ user, onLogout }: { user: User; onLogout: () => void }) {
  const name = [user.first_name, user.last_name].filter(Boolean).join(" ");
  const group = user.role || (user.is_superuser ? "Superuser" : "No group");
  return (
    <div className="flex items-center gap-1">
      <Link
        to={`/users/${user.id}`}
        title={user.email}
        className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg px-2 py-1.5 transition-colors hover:bg-white/10 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <span
          aria-hidden="true"
          className="grid size-9 shrink-0 place-items-center rounded-full bg-white/10 text-xs font-semibold text-white ring-1 ring-white/15 ring-inset"
        >
          {initials(user.email)}
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium text-zinc-100">{name || user.email}</span>
          <span className="block truncate text-xs text-zinc-400" title={name ? user.email : undefined}>
            {name ? user.email : group}
          </span>
        </span>
      </Link>
      <button
        type="button"
        onClick={onLogout}
        aria-label="Log out"
        title="Log out"
        className="grid size-8 shrink-0 cursor-pointer place-items-center rounded-lg text-zinc-400 transition-colors hover:bg-white/10 hover:text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <LogoutIcon className="size-4" />
      </button>
    </div>
  );
}

// contentWidth becomes a CSS variable, because the action bar has to line up with it.
export function Shell({ children, contentWidth = "72rem" }: { children: ReactNode; contentWidth?: string }) {
  const { user, siteName } = useAuth();
  // Scripts are told which screen is open (see extensions.tsx).
  useScreenWatch();
  const loc = useLocation();
  const nav = useNavigate();
  const [navOpen, setNavOpen] = useState(false);
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);

  // When a request fails, its entries are just left out.
  const snippetTypes = useSnippetTypes();
  const { data: settingTypesData } = useApiQuery<{ types: SettingType[] }>("/settings-types", { staleTime: 5 * 60_000 });
  const settingTypes = settingTypesData?.types ?? [];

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
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Hiding an entry is a convenience: the API checks the permission itself.
  const can = (perm?: string) => !perm || hasPermission(user, perm);

  const contentItems: NavItem[] = [
    { to: "/pages", label: "Pages", icon: <PagesIcon className="size-4" />, perm: PERM.pageView },
    { to: "/media", label: "Images", icon: <ImageIcon className="size-4" />, perm: PERM.mediaView },
    { to: "/documents", label: "Documents", icon: <FileIcon className="size-4" />, perm: PERM.mediaView },
  ];
  // Direct types get their own entry, the others share the Snippets one.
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
  const isDirectSnippetPage = snippetTypes.some((t) => loc.pathname === `/snippets/${t.table}`);
  if (snippetTypes.some((t) => !t.direct)) {
    contentItems.push({ to: "/snippets", label: "Snippets", icon: <SnippetIcon className="size-4" />, perm: PERM.snippetView });
  }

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
  const isDirectSettingsPage = settingTypes.some((t) => loc.pathname === `/settings/${t.table}`);

  // Entries that scripts registered (see extensions.tsx).
  const registered = useRegistry();
  for (const n of registered.nav) {
    const item: NavItem = { to: n.to, label: n.label, icon: <ExtensionIcon className="size-4" />, perm: n.perm };
    if (n.group === "site") siteItems.push(item);
    else contentItems.push(item);
  }

  const visibleContent = contentItems.filter((i) => can(i.perm));
  const visibleSite = siteItems.filter((i) => can(i.perm));
  const showTeam = can(PERM.userManage);

  const sidebar = (
    <aside
      id="admin-sidebar"
      className={`flex w-64 shrink-0 flex-col bg-zinc-900 p-4 max-lg:fixed max-lg:inset-y-0 max-lg:left-0 max-lg:z-50 max-lg:overflow-y-auto max-lg:shadow-2xl lg:sticky lg:top-0 lg:h-screen ${
        // invisible also takes the closed sidebar out of the tab order.
        navOpen ? "max-lg:translate-x-0 max-lg:visible" : "max-lg:-translate-x-full max-lg:invisible"
      }`}
    >
      <div className="flex items-center gap-2.5 px-2">
        <Link
          to="/"
          onClick={() => setNavOpen(false)}
          aria-label="Dashboard"
          title="Dashboard"
          className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <img src={mark} alt="" width={40} height={40} className="size-10 shrink-0 rounded-lg object-contain" />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-base font-semibold tracking-tight text-white">goTail</span>
            {siteName && (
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

      <nav className="mt-3 flex-1 space-y-1" aria-label="Admin sections">
        <NavGroup>
          {/* Not behind a permission: every account may search. */}
          <SearchButton onOpen={() => setNavOpen(false)} />
        </NavGroup>
        {visibleContent.length > 0 && (
          <NavGroup title="Content">
            {visibleContent.map((item) => (
              <NavLink
                key={item.to}
                item={item}
                // A direct type's own page would match /snippets by prefix too.
                active={isActive(loc.pathname, item.to) && (item.to !== "/snippets" || !isDirectSnippetPage)}
                onNavigate={() => setNavOpen(false)}
              />
            ))}
          </NavGroup>
        )}
        {showTeam && (
          <NavGroup title="Team">
            <NavLink
              item={{ to: "/users", label: "Users", icon: <UsersIcon className="size-4" /> }}
              active={isActive(loc.pathname, "/users")}
              onNavigate={() => setNavOpen(false)}
            />
          </NavGroup>
        )}
        {visibleSite.length > 0 && (
          <NavGroup title="Site">
            {visibleSite.map((item) => (
              <NavLink
                key={item.to}
                item={item}
                // A direct type's own page would match /settings by prefix too.
                active={isActive(loc.pathname, item.to) && (item.to !== "/settings" || !isDirectSettingsPage)}
                onNavigate={() => setNavOpen(false)}
              />
            ))}
          </NavGroup>
        )}
      </nav>

      <div className="mt-4 border-t border-white/10 pt-3">
        {user && <AccountRow user={user} onLogout={() => void logout().then(() => nav("/login"))} />}
      </div>
    </aside>
  );

  return (
    <div className="flex min-h-screen bg-background">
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
            <img src={mark} alt="" width={24} height={24} className="size-6 rounded-md object-contain" />
            goTail
          </span>
          {siteName && <span className="truncate text-sm text-muted">{siteName}</span>}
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
              {children}
            </div>
            {/* FormActionBar fills this; it is hidden while empty. */}
            <div ref={setBarSlot} className="sticky bottom-0 z-20 empty:hidden" />
          </ActionBarSlotContext.Provider>
        </main>
      </div>
    </div>
  );
}
