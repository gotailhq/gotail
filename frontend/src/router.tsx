import { createBrowserRouter, Outlet } from "react-router-dom";
import { RequireAuth } from "./auth";
import { Shell } from "./chrome";
import { DashboardPage } from "./pages/dashboard";
import { DocumentsListPage } from "./pages/documents-list";
import { LoginPage } from "./pages/login";
import { SetupPage } from "./pages/setup";
import { MediaListPage } from "./pages/media-list";
import { NotFoundPage } from "./pages/not-found";
import { PageEditPage } from "./pages/page-edit";
import { PageNewPage } from "./pages/page-new";
import { PagesListPage } from "./pages/pages-list";
import { PageRevisionsPage } from "./pages/revisions";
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

// basename "/admin": the SPA is served under /admin/ by the Go binary.
export const router = createBrowserRouter(
  [
    { path: "/login", element: <LoginPage /> },
    { path: "/setup", element: <SetupPage /> },
    {
      element: (
        <RequireAuth>
          <Shell>
            <Outlet />
          </Shell>
        </RequireAuth>
      ),
      children: [
        { index: true, element: <DashboardPage /> },
        { path: "pages", element: <PagesListPage /> },
        { path: "pages/new", element: <PageNewPage /> },
        { path: "pages/:id", element: <PageEditPage /> },
        { path: "pages/:id/revisions", element: <PageRevisionsPage /> },
        { path: "snippets", element: <SnippetsIndexPage /> },
        { path: "snippets/:table", element: <SnippetsListPage /> },
        { path: "snippets/:table/new", element: <SnippetFormPage mode="new" /> },
        { path: "snippets/:table/:id", element: <SnippetFormPage mode="edit" /> },
        { path: "media", element: <MediaListPage /> },
        { path: "documents", element: <DocumentsListPage /> },
        { path: "users", element: <UsersListPage /> },
        { path: "users/new", element: <UserFormPage /> },
        { path: "users/:id", element: <UserDetailPage /> },
        { path: "settings", element: <SettingsPage /> },
        { path: "settings/sites", element: <SitesListPage /> },
        { path: "settings/sites/new", element: <SiteFormPage mode="new" /> },
        { path: "settings/sites/:id", element: <SiteFormPage mode="edit" /> },
        // Declared after the static sites routes so /settings/sites wins.
        { path: "settings/:table", element: <SettingFormPage /> },
        // Unknown client routes (and router errors) render the admin's own
        // not-found screen instead of React Router's default error page.
        { path: "*", element: <NotFoundPage />, errorElement: <NotFoundPage /> },
      ],
    },
  ],
  { basename: "/admin" }
);
