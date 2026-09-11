// Admin chrome: dark sidebar + scrollable content column.

import type { ReactNode } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { logout, useAuth } from "./auth";

const NAV = [
  { to: "/", label: "Dashboard" },
  { to: "/pages", label: "Pages" },
  { to: "/media", label: "Images" },
  { to: "/users", label: "Users" },
  { to: "/settings", label: "Settings" },
];

function isActive(pathname: string, to: string) {
  if (to === "/") return pathname === "/";
  return pathname === to || pathname.startsWith(to + "/");
}

export function Shell({ children, contentClass = "max-w-5xl" }: { children: ReactNode; contentClass?: string }) {
  const { user, siteName } = useAuth();
  const loc = useLocation();
  const nav = useNavigate();

  return (
    <div className="flex h-screen">
      <aside className="flex w-56 shrink-0 flex-col bg-zinc-900 p-4">
        <Link to="/" className="mb-6 block px-3 text-lg font-bold tracking-tight text-white hover:text-blue-300">
          goTails
        </Link>
        <nav className="space-y-1">
          {NAV.map((item) => (
            <Link
              key={item.to}
              to={item.to}
              className={`block rounded-md px-3 py-2 text-sm ${
                isActive(loc.pathname, item.to)
                  ? "bg-blue-600 font-medium text-white"
                  : "text-slate-300 hover:bg-zinc-800 hover:text-white"
              }`}
            >
              {item.label}
            </Link>
          ))}
        </nav>
        <div className="mt-auto space-y-2 border-t border-white/10 pt-4">
          <a href="/" target="_blank" rel="noopener" className="block px-3 text-xs text-slate-400 hover:text-white">
            View site{siteName ? ` (${siteName})` : ""}
          </a>
          {user && (
            <div className="px-3">
              <div className="truncate text-xs text-slate-400" title={user.email}>
                {user.email}
              </div>
              <button
                onClick={() => {
                  void logout().then(() => nav("/login"));
                }}
                className="mt-1 cursor-pointer rounded-md px-3 py-1.5 text-xs font-medium text-slate-300 hover:bg-zinc-800 hover:text-white"
              >
                Log out
              </button>
            </div>
          )}
        </div>
      </aside>
      <main className="flex-1 overflow-y-auto px-7 py-6">
        <div className={contentClass}>{children}</div>
      </main>
    </div>
  );
}
