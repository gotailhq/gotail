// Admin chrome: dark sidebar (Wagtail style), off-canvas on narrow screens,
// plus the scrollable content column. The item list mirrors the sections the
// JSON API exposes: pages, media, every registered snippet type, users, sites.

import { useEffect, useState, type ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { Button } from "@heroui/react";
import { logout, useAuth } from "./auth";
import { mark } from "./brand";
import { initials } from "./format";
import { fetchSnippetTypes, type SnippetType } from "./blocks/chooserdata";
import {
  CloseIcon,
  FileIcon,
  GlobeIcon,
  HomeIcon,
  ImageIcon,
  LogoutIcon,
  MenuIcon,
  PagesIcon,
  SettingsIcon,
  SnippetIcon,
  UsersIcon,
} from "./icons";

type NavItem = { to: string; label: string; icon: ReactNode };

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

export function Shell({ children, contentClass = "max-w-6xl" }: { children: ReactNode; contentClass?: string }) {
  const { user, siteName } = useAuth();
  const loc = useLocation();
  const nav = useNavigate();
  const [navOpen, setNavOpen] = useState(false);
  const [snippetTypes, setSnippetTypes] = useState<SnippetType[]>([]);

  // Snippet types are registered by the project, so the section is built from
  // the API rather than hardcoded. A failure just leaves the group out.
  useEffect(() => {
    let alive = true;
    fetchSnippetTypes()
      .then((types) => {
        if (alive) setSnippetTypes(types);
      })
      .catch(() => undefined);
    return () => {
      alive = false;
    };
  }, []);

  // The off-canvas sidebar closes itself on route change and on Escape.
  useEffect(() => setNavOpen(false), [loc.pathname]);
  useEffect(() => {
    if (!navOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setNavOpen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navOpen]);

  const dashboardItem: NavItem = { to: "/", label: "Dashboard", icon: <HomeIcon className="size-4" /> };
  const contentItems: NavItem[] = [
    { to: "/pages", label: "Pages", icon: <PagesIcon className="size-4" /> },
    { to: "/media", label: "Images", icon: <ImageIcon className="size-4" /> },
    { to: "/documents", label: "Documents", icon: <FileIcon className="size-4" /> },
  ];
  // Snippet types are registered by the project. They live behind one
  // directory entry (/snippets), which lists the registered models, so a
  // project with many types never crowds the sidebar.
  if (snippetTypes.length > 0) {
    contentItems.push({ to: "/snippets", label: "Snippets", icon: <SnippetIcon className="size-4" /> });
  }

  const sidebar = (
    <aside
      id="admin-sidebar"
      className={`flex w-64 shrink-0 flex-col bg-zinc-900 p-4 max-lg:fixed max-lg:inset-y-0 max-lg:left-0 max-lg:z-50 max-lg:overflow-y-auto max-lg:shadow-2xl lg:sticky lg:top-0 lg:h-screen ${
        // Off-canvas on narrow screens: while closed it is also `invisible`, so
        // its links and buttons stay out of the tab order and away from
        // assistive technology (visibility, unlike a transform, removes them).
        navOpen ? "max-lg:translate-x-0 max-lg:visible" : "max-lg:-translate-x-full max-lg:invisible"
      }`}
    >
      <div className="flex items-center gap-2.5 px-2">
        <img src={mark} alt="" width={36} height={36} className="size-9 shrink-0 rounded-lg bg-white object-contain ring-1 ring-white/15" />
        <span className="min-w-0 flex-1">
          <span className="block truncate text-base font-semibold tracking-tight text-white">goTail</span>
          {siteName && (
            <span className="block truncate text-xs text-zinc-400" title={siteName}>
              {siteName}
            </span>
          )}
        </span>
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
          <NavLink item={dashboardItem} active={isActive(loc.pathname, dashboardItem.to)} onNavigate={() => setNavOpen(false)} />
        </NavGroup>
        <NavGroup title="Content">
          {contentItems.map((item) => (
            <NavLink key={item.to} item={item} active={isActive(loc.pathname, item.to)} onNavigate={() => setNavOpen(false)} />
          ))}
        </NavGroup>
        <NavGroup title="Team">
          <NavLink
            item={{ to: "/users", label: "Users", icon: <UsersIcon className="size-4" /> }}
            active={isActive(loc.pathname, "/users")}
            onNavigate={() => setNavOpen(false)}
          />
        </NavGroup>
        <NavGroup title="Site">
          <NavLink
            item={{ to: "/settings", label: "Settings", icon: <SettingsIcon className="size-4" /> }}
            active={isActive(loc.pathname, "/settings")}
            onNavigate={() => setNavOpen(false)}
          />
        </NavGroup>
      </nav>

      <div className="mt-4 space-y-1 border-t border-white/10 pt-3">
        <a
          href="/"
          target="_blank"
          rel="noopener noreferrer"
          className="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm text-zinc-300 hover:bg-white/10 hover:text-white"
        >
          <GlobeIcon className="size-4 shrink-0 opacity-80" />
          <span className="truncate">View site</span>
        </a>
        {user && (
          <div className="flex items-center gap-2.5 rounded-lg px-3 py-2">
            <span className="grid size-8 shrink-0 place-items-center rounded-full bg-white/10 text-xs font-semibold text-white" aria-hidden="true">
              {initials(user.email)}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-xs text-zinc-300" title={user.email}>
                {user.email}
              </span>
              <button
                type="button"
                onClick={() => {
                  void logout().then(() => nav("/login"));
                }}
                className="mt-0.5 inline-flex cursor-pointer items-center gap-1.5 py-1 text-xs text-zinc-400 hover:text-white"
              >
                <LogoutIcon className="size-3.5" />
                Log out
              </button>
            </span>
          </div>
        )}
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
            <img src={mark} alt="" width={24} height={24} className="size-6 rounded-md bg-white object-contain" />
            goTail
          </span>
          {siteName && <span className="truncate text-sm text-muted">{siteName}</span>}
        </header>

        <main id="admin-main" className="flex-1 px-4 py-6 sm:px-6 lg:px-8">
          <div className={`mx-auto w-full ${contentClass}`}>{children}</div>
        </main>
      </div>
    </div>
  );
}
