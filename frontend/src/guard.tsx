// Permission checks for whole screens. They only explain a refusal; the API is what
// refuses the request (Go: requirePerm).

import { type ReactNode } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Button } from "@heroui/react";
import { EmptyState, PageHeader } from "./ui";
import { LockIcon } from "./icons";
import { hasPermission, PERM, useAuth, useCan } from "./auth";
import { NotFoundPage } from "./pages/not-found";
import { useDocumentTitle } from "./hooks";

const reasons: Record<string, string> = {
  "page:view": "viewing the page tree",
  "snippet:view": "viewing snippets",
  "media:view": "browsing the image and document libraries",
  "user:manage": "managing accounts",
  "settings:view": "opening settings",
  "audit:view": "reading the audit log",
};

// NoAdminAccessPage replaces every screen for a group without admin:access. Such accounts
// are normal: a project may use GoTail's accounts for its own pages.
export function NoAdminAccessPage() {
  const { user } = useAuth();
  const nav = useNavigate();
  useDocumentTitle("No admin access");

  return (
    <div className="grid min-h-screen place-items-center p-6">
      <div className="w-full max-w-lg">
        <EmptyState
          icon={<LockIcon className="size-5" />}
          title="You do not have access to the admin"
          description={
            <>
              You are signed in as <span className="font-medium">{user?.email}</span>, but your group does not
              allow using the admin. Ask an account manager to grant it.
            </>
          }
          action={
            <Button size="sm" variant="primary" onPress={() => nav("/logout", { state: "asked" })}>
              Sign out
            </Button>
          }
        />
      </div>
    </div>
  );
}

export function RequireAdminAccess({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();
  if (loading) return null;
  if (user && !hasPermission(user, PERM.adminAccess)) return <NoAdminAccessPage />;
  return children;
}

export function ForbiddenPage({ perm }: { perm?: string }) {
  const { user } = useAuth();
  useDocumentTitle("No access");

  const what = perm ? reasons[perm] : undefined;

  return (
    <div>
      <PageHeader title="No access" description="This part of the admin is not in your group." />
      <EmptyState
        icon={<LockIcon className="size-5" />}
        title="You do not have access to this section"
        description={
          <>
            {what ? `Your group does not allow ${what}. ` : "Your group does not allow this. "}
            Ask an account manager to grant your group the permission, or to move you to another group.
          </>
        }
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Link to="/">
              <Button size="sm" variant="primary">
                Back to the dashboard
              </Button>
            </Link>
            {user && (
              <Link to={`/users/${user.id}`}>
                <Button size="sm" variant="outline">
                  Your profile
                </Button>
              </Link>
            )}
          </div>
        }
      />
    </div>
  );
}

export function RequirePermission({ perm, children }: { perm: string; children: ReactNode }) {
  const { user, loading } = useAuth();
  const can = useCan();
  if (loading) return null;
  if (can(perm)) return children;
  return hasPermission(user, perm) ? <NotFoundPage /> : <ForbiddenPage perm={perm} />;
}
