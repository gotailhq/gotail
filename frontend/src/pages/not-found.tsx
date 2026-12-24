import { Link } from "react-router-dom";
import { Button } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { EmptyState, PageHeader } from "../ui";
import { WarningIcon } from "../icons";
import { useDocumentTitle } from "../hooks";

export function NotFoundPage() {
  useDocumentTitle("Not found");
  return (
    <div>
      <PageHeader title="Not found" description="That admin screen does not exist." />
      <EmptyState
        icon={<WarningIcon className="size-5" />}
        title="We could not find this page"
        description="The link may be out of date, or the address may have a typo."
        action={
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Link to="/">
              <Button size="sm" variant="primary">
                Back to the dashboard
              </Button>
            </Link>
            <Allowed perm={PERM.pageView}>
              <Link to="/pages">
                <Button size="sm" variant="outline">
                  Browse pages
                </Button>
              </Link>
            </Allowed>
          </div>
        }
      />
    </div>
  );
}
