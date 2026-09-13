import { useEffect, useState } from "react";
import { Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, ErrorBanner, Loading, PageHeader } from "../ui";

type SettingsData = { locales: string; show_sites: boolean };

export function SettingsPage() {
  const [data, setData] = useState<SettingsData | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<SettingsData>("/settings").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
  }, []);

  if (error) return <ErrorBanner>{error}</ErrorBanner>;
  if (!data) return <Loading />;

  return (
    <div>
      <PageHeader title="Site settings" />

      <Card className="max-w-xl">
        <Card.Content>
          <dl className="text-sm">
            <div className="flex gap-4">
              <dt className="w-28 shrink-0 text-muted">Locales</dt>
              <dd>{data.locales || "—"}</dd>
            </div>
          </dl>
        </Card.Content>
        {data.show_sites && (
          <Card.Footer className="gap-3">
            <ActionButton to="/settings/sites">Manage sites</ActionButton>
            <ActionButton to="/settings/sites/new" variant="outline">
              Add site
            </ActionButton>
          </Card.Footer>
        )}
      </Card>
    </div>
  );
}
