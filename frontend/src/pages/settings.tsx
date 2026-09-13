import { useEffect, useState } from "react";
import { Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, ErrorBanner, MutedText, PageHeader, SectionTitle } from "../ui";
import { GlobeIcon } from "../icons";
import { useAuth } from "../auth";
import { useDocumentTitle } from "../hooks";

type SettingsData = { locales: string; show_sites: boolean };

function Row({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex flex-wrap gap-x-4 gap-y-1 border-b border-separator py-2 last:border-0">
      <dt className="w-40 shrink-0 text-sm text-muted">{label}</dt>
      <dd className="text-sm">{value || "—"}</dd>
    </div>
  );
}

// Settings is an overview: goTail keeps configuration in Go code (Config in the
// project's main package), so the screen surfaces what the server reports and
// links to the parts of the project that are configured there.
export function SettingsPage() {
  const [data, setData] = useState<SettingsData | null>(null);
  const [error, setError] = useState("");
  const { siteName, user } = useAuth();
  useDocumentTitle("Settings");

  useEffect(() => {
    api
      .get<SettingsData>("/settings")
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
  }, []);

  return (
    <div>
      <PageHeader title="Settings" description="Project configuration and shortcuts to the sections you can edit." />

      {error && <ErrorBanner>{error}</ErrorBanner>}
      
      {data && (
        <div className="max-w-3xl space-y-5">
          <Card>
            <Card.Header>
              <SectionTitle>Site</SectionTitle>
            </Card.Header>
            <Card.Content>
              <dl>
                <Row label="Site name" value={siteName || "—"} />
                <Row label="Locales" value={data.locales} />
                <Row
                  label="Signed in as"
                  value={
                    <span className="inline-flex items-center gap-2">
                      {user?.email}
                      {user?.is_superuser && <span className="text-xs text-muted">superuser</span>}
                    </span>
                  }
                />
              </dl>
              <MutedText className="mt-3 block">
                The site name, database, media directory and secret key live in the project's Go configuration, not in the database.
              </MutedText>
            </Card.Content>
          </Card>

          {data.show_sites && (
            <Card>
              <Card.Header>
                <SectionTitle>Sites</SectionTitle>
              </Card.Header>
              <Card.Content className="space-y-3">
                <p className="text-sm text-muted">
                  Each site maps a hostname to the page that serves <code className="font-mono">/</code> for that host. Exact hostnames win
                  over the default site.
                </p>
                <div className="flex flex-wrap gap-2">
                  <ActionButton to="/settings/sites" icon={<GlobeIcon className="size-4" />}>
                    Manage sites
                  </ActionButton>
                  <ActionButton to="/settings/sites/new" variant="outline">
                    Add site
                  </ActionButton>
                </div>
              </Card.Content>
            </Card>
          )}
        </div>
      )}
    </div>
  );
}
