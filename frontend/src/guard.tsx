// Screen-level permission gate and the screen it shows when the gate is closed.
//
// Hiding a section from the sidebar is only half the job: a bookmark, an old
// link or a typed address still reaches the route. RequirePermission answers
// those with a plain explanation instead of a half-rendered screen whose
// requests all fail with 403.
//
// This is a courtesy, not the authority: the API's requirePerm middleware
// refuses the request whatever the SPA renders.

import { type ReactNode } from "react";
import { Link } from "react-router-dom";
import { Button } from "@heroui/react";
import { EmptyState, PageHeader } from "./ui";
import { LockIcon } from "./icons";
import { hasPermission, useAuth } from "./auth";
import { useDocumentTitle } from "./hooks";

// What the missing permission means, said in the editor's language rather than
// in permission keys.
const reasons: Record<string, string> = {
  "page:view": "viewing the page tree",
  "snippet:view": "viewing snippets",
  "media:view": "browsing the image and document libraries",
  "user:manage": "managing accounts",
  "settings:view": "opening settings",
  "audit:view": "reading the audit log",
};

export function ForbiddenPage({ perm }: { perm?: string }) {
  const { user } = useAuth();
  useDocumentTitle("No access");

  const what = perm ? reasons[perm] : undefined;
  const noGroup = !!user && !user.is_superuser && (user.permissions ?? []).length === 0;

  return (
    <div>
      <PageHeader title="No access" description="This part of the admin is not in your group." />
      <EmptyState
        icon={<LockIcon className="size-5" />}
        title="You do not have access to this section"
        description={
          <>
            {what ? `Your group does not allow ${what}. ` : "Your group does not allow this. "}
            {noGroup
              ? "Your account has not been given a group yet, so it has no access at all — the dashboard and your own profile still work."
              : "Ask an account manager to grant your group the permission, or to move you to another group."}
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

// RequirePermission renders children only when the account holds perm.
export function RequirePermission({ perm, children }: { perm: string; children: ReactNode }) {
  const { user, loading } = useAuth();
  // The session (and with it the permission list) resolves before the shell
  // renders, so this only matters on the first paint after a reload.
  if (loading) return null;
  if (!hasPermission(user, perm)) return <ForbiddenPage perm={perm} />;
  return children;
}
