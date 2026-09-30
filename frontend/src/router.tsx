import { createBrowserRouter, Outlet } from "react-router-dom";
import { PERM, RequireAuth } from "./auth";
import { Shell } from "./chrome";
import { ExtensionRoute } from "./extensions";
import { RequireAdminAccess, RequirePermission } from "./guard";
import { AuditLogPage } from "./pages/audit-log";
import { DashboardPage } from "./pages/dashboard";
import { DocumentDetailPage } from "./pages/document-detail";
import { DocumentsListPage } from "./pages/documents-list";
import { GroupFormPage } from "./pages/group-form";
import { GroupsListPage } from "./pages/groups-list";
import { LoginPage } from "./pages/login";
import { SetupPage } from "./pages/setup";
import { MediaDetailPage } from "./pages/media-detail";
import { MediaListPage } from "./pages/media-list";
import { NotFoundPage } from "./pages/not-found";
import { PageEditRoute } from "./pages/page-edit";
import { PageNewPage } from "./pages/page-new";
import { PagesListPage } from "./pages/pages-list";
import { PageRevisionsPage, SnippetRevisionsPage } from "./pages/revisions";
import { RedirectFormPage } from "./pages/redirect-form";
import { RedirectsPage } from "./pages/redirects";
import { SettingFormPage } from "./pages/setting-form";
import { SettingsPage } from "./pages/settings";
import { SiteFormPage } from "./pages/site-form";
import { SitesListPage } from "./pages/sites-list";
import { SnippetFormPage } from "./pages/snippet-form";
import { SnippetsIndexPage } from "./pages/snippets-index";
import { SnippetsListPage } from "./pages/snippets-list";
import { UserDetailPage } from "./pages/user-detail";
import { UserFormPage } from "./pages/user-form";
import { UsersListPage } from "./pages/users-list";

// Every screen is in the bundle. They were split per route for a while, and the
// numbers did not support it: a screen is 1.6–6.7 kB, so splitting saved about
// 54 kB gzipped on a cold load while adding a request the first time each screen
// is opened in a session — a round trip at the exact moment someone is waiting.
// With the assets cached immutably under a build id (see web.go), a returning
// visitor fetches only index.html either way, so the split bought almost
// nothing. The weight that is worth deferring is not a screen: it is the
// date/number pickers behind the form controls (see fields.tsx).

// Permission keys the screens are gated on come from auth.tsx (PERM), the same
// ones the sidebar hides entries with: a section is hidden and refused by the
// same key. gate wraps a screen in its permission check.
const gate = (perm: string, element: React.ReactElement) => (
  <RequirePermission perm={perm}>{element}</RequirePermission>
);

// basename "/admin": the SPA is served under /admin/ by the Go binary.
export const router = createBrowserRouter(
  [
    { path: "/login", element: <LoginPage /> },
    { path: "/setup", element: <SetupPage /> },
    {
      element: (
        <RequireAuth>
          {/* Every admin route requires admin:access, so an account whose group
              does not allow the admin is told once instead of screen by screen. */}
          <RequireAdminAccess>
            <Shell>
              <Outlet />
            </Shell>
          </RequireAdminAccess>
        </RequireAuth>
      ),
      children: [
        { index: true, element: <DashboardPage /> },
        { path: "pages", element: gate(PERM.pageView, <PagesListPage />) },
        { path: "pages/new", element: gate(PERM.pageView, <PageNewPage />) },
        { path: "pages/:id", element: gate(PERM.pageView, <PageEditRoute />) },
        { path: "pages/:id/revisions", element: gate(PERM.pageView, <PageRevisionsPage />) },
        { path: "snippets", element: gate(PERM.snippetView, <SnippetsIndexPage />) },
        { path: "snippets/:table", element: gate(PERM.snippetView, <SnippetsListPage />) },
        { path: "snippets/:table/new", element: gate(PERM.snippetView, <SnippetFormPage mode="new" />) },
        { path: "snippets/:table/:id", element: gate(PERM.snippetView, <SnippetFormPage mode="edit" />) },
        { path: "snippets/:table/:id/revisions", element: gate(PERM.snippetView, <SnippetRevisionsPage />) },
        { path: "media", element: gate(PERM.mediaView, <MediaListPage />) },
        { path: "media/:id", element: gate(PERM.mediaView, <MediaDetailPage />) },
        { path: "documents", element: gate(PERM.mediaView, <DocumentsListPage />) },
        { path: "documents/:id", element: gate(PERM.mediaView, <DocumentDetailPage />) },
        { path: "users", element: gate(PERM.userManage, <UsersListPage />) },
        { path: "users/new", element: gate(PERM.userManage, <UserFormPage />) },
        // Not gated: every account may open its own profile. The API allows
        // self-access and refuses anyone else's record.
        { path: "users/:id", element: <UserDetailPage /> },
        { path: "settings", element: gate(PERM.settingsView, <SettingsPage />) },
        { path: "settings/sites", element: gate(PERM.settingsView, <SitesListPage />) },
        { path: "settings/sites/new", element: gate(PERM.settingsView, <SiteFormPage mode="new" />) },
        { path: "settings/sites/:id", element: gate(PERM.settingsView, <SiteFormPage mode="edit" />) },
        { path: "settings/groups", element: gate(PERM.settingsView, <GroupsListPage />) },
        { path: "settings/groups/new", element: gate(PERM.settingsView, <GroupFormPage mode="new" />) },
        { path: "settings/groups/:name", element: gate(PERM.settingsView, <GroupFormPage mode="edit" />) },
        { path: "settings/redirects", element: gate(PERM.settingsView, <RedirectsPage />) },
        { path: "settings/redirects/new", element: gate(PERM.settingsView, <RedirectFormPage mode="new" />) },
        { path: "settings/redirects/:id", element: gate(PERM.settingsView, <RedirectFormPage mode="edit" />) },
        // Declared after the static sites/groups/redirects routes so those win.
        { path: "settings/:table", element: gate(PERM.settingsView, <SettingFormPage />) },
        // The audit log is readable by anyone with audit:view, including groups
        // that cannot open Settings itself.
        { path: "audit", element: gate(PERM.auditView, <AuditLogPage />) },
        // Unknown client routes (and router errors) render the admin's own
        // not-found screen instead of React Router's default error page.
        // A page a script registered answers for its own path; anything else
        // renders the admin's not-found screen.
        { path: "*", element: <ExtensionRoute />, errorElement: <NotFoundPage /> },
      ],
    },
  ],
  { basename: "/admin" }
);
