import { useRouteError } from "react-router-dom";
import { Button } from "@heroui/react";
import { EmptyState } from "../ui";
import { WarningIcon } from "../icons";
import { useDocumentTitle } from "../hooks";

// Shown in place of a screen that failed to render.
export function ScreenErrorPage() {
  const error = useRouteError();
  useDocumentTitle("Something went wrong");
  return (
    <div className="grid flex-1 place-items-center p-6">
      <EmptyState
        icon={<WarningIcon className="size-5" />}
        title="Something went wrong on this screen"
        description={error instanceof Error ? error.message : "The browser console may say more."}
        action={
          <Button size="sm" variant="primary" onPress={() => window.location.reload()}>
            Reload the page
          </Button>
        }
      />
    </div>
  );
}
