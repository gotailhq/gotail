import { Allowed, PERM } from "../auth";
import { ButtonLink } from "../buttons";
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
            <ButtonLink to="/">Back to the dashboard</ButtonLink>
            <Allowed perm={PERM.pageView}>
              <ButtonLink to="/pages" variant="outline">
                Browse pages
              </ButtonLink>
            </Allowed>
          </div>
        }
      />
    </div>
  );
}
