import { Fragment } from "react";
import { createBrowserRouter, Outlet, useLocation } from "react-router-dom";
import { LogoutPage, PERM, RequireAuth } from "./auth";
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
import { ScreenErrorPage } from "./pages/screen-error";
import { PageEditPage } from "./pages/page-edit";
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

// Screens are not loaded lazily: each is only a few kB, so a request would cost more than
// it saves.

// Fresh gives each address its own screen. The router reuses the element of a route, so what
// was typed or opened on one page would otherwise carry over to the next.
function Fresh({ children }: { children: React.ReactElement }) {
  return <Fragment key={useLocation().pathname}>{children}</Fragment>;
}

const gate = (perm: string, element: React.ReactElement) => (
  <RequirePermission perm={perm}>
    <Fresh>{element}</Fresh>
  </RequirePermission>
);

export const router = createBrowserRouter(
  [
    { path: "/login", element: <LoginPage />, errorElement: <ScreenErrorPage /> },
    { path: "/logout", element: <LogoutPage /> },
    { path: "/setup", element: <SetupPage />, errorElement: <ScreenErrorPage /> },
    {
      errorElement: <ScreenErrorPage />,
      element: (
        <RequireAuth>
          <RequireAdminAccess>
            <Shell>
              <Outlet />
            </Shell>
          </RequireAdminAccess>
        </RequireAuth>
      ),
      // The error screen of a route takes its place, and the sidebar around it stays.
      children: [
        {
          errorElement: <ScreenErrorPage />,
          children: [
            { index: true, element: <DashboardPage /> },
            { path: "pages", element: gate(PERM.pageView, <PagesListPage />) },
            { path: "pages/new", element: gate(PERM.pageView, <PageNewPage />) },
            { path: "pages/:id", element: gate(PERM.pageView, <PageEditPage />) },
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
            // Not gated: every account may open its own profile, and the API checks the rest.
            { path: "users/:id", element: <Fresh><UserDetailPage /></Fresh> },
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
            { path: "settings/:table", element: gate(PERM.settingsView, <SettingFormPage />) },
            { path: "audit", element: gate(PERM.auditView, <AuditLogPage />) },
            { path: "*", element: <ExtensionRoute /> },
          ],
        },
      ],
    },
  ],
  { basename: "/admin" }
);
