import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { Card, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, EmptyState, ErrorBanner, MutedText, PageHeader, SectionTitle, TableSurface } from "../ui";
import { GlobeIcon, SettingsIcon } from "../icons";
import { useDocumentTitle } from "../hooks";

type SettingsData = { locales: string; show_sites: boolean };
// icon is three-state: null when no icon was registered (show the section's
// default glyph), "" when explicitly disabled, or a /static/ URL. direct
// marks types that get their own sidebar entry instead of being listed here.
type SettingType = { table: string; display_name: string; description: string; icon: string | null; direct: boolean };

// Settings is the project configuration screen: site management on top, then a
// directory of registered setting types (each one editable row) as a table,
// mirroring the snippets directory.
export function SettingsPage() {
  const [data, setData] = useState<SettingsData | null>(null);
  const [types, setTypes] = useState<SettingType[] | null>(null);
  const [error, setError] = useState("");
  useDocumentTitle("Settings");

  // Direct types live in the sidebar, so only the rest are listed here; when
  // none remain, the table is hidden entirely.
  const listed = (types ?? []).filter((t) => !t.direct);

  useEffect(() => {
    api
      .get<SettingsData>("/settings")
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
    api
      .get<{ types: SettingType[] }>("/settings-types")
      .then((r) => setTypes(r.types))
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
  }, []);

  return (
    <div>
      <PageHeader title="Settings" description="Project configuration: site management and editable setting types." />

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

      <div className="max-w-4xl space-y-5">
        {data?.show_sites && (
          <Card>
            <Card.Header>
              <SectionTitle>Sites</SectionTitle>
            </Card.Header>
            <Card.Content className="space-y-3">
              <p className="text-sm text-muted">
                Each site maps a hostname to the page that serves <code className="font-mono">/</code> for that host. Exact
                hostnames win over the default site.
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

        {types && types.length === 0 && (
          <EmptyState
            icon={<SettingsIcon className="size-5" />}
            title="No setting types registered"
            description="Setting types are declared in the project's Go code with app.RegisterSetting, then managed here."
          />
        )}

        {listed.length > 0 && (
          <>
            <TableSurface>
              <Table variant="secondary">
                <Table.ScrollContainer>
                  <Table.Content aria-label="Setting types">
                    <Table.Header>
                      <Table.Column isRowHeader style={{ minWidth: "240px" }}>Setting type</Table.Column>
                      <Table.Column style={{ minWidth: "180px" }}>Table</Table.Column>
                      <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {listed.map((t) => (
                        <Table.Row key={t.table}>
                          <Table.Cell>
                            <span className="flex items-center gap-2">
                              {t.icon === null ? (
                                <SettingsIcon className="size-4 shrink-0 text-muted" />
                              ) : t.icon ? (
                                <img src={t.icon} alt="" className="size-4 shrink-0" />
                              ) : null}
                              <Link to={`/settings/${t.table}`} className="font-medium text-accent hover:underline">
                                {t.display_name}
                              </Link>
                            </span>
                            {t.description && <MutedText className="mt-1 block text-xs">{t.description}</MutedText>}
                          </Table.Cell>
                          <Table.Cell className="font-mono text-xs text-muted">{t.table}</Table.Cell>
                          <Table.Cell style={{ textAlign: "right" }}>
                            <ActionButton to={`/settings/${t.table}`} variant="ghost">
                              Edit
                            </ActionButton>
                          </Table.Cell>
                        </Table.Row>
                      ))}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            </TableSurface>
          </>
        )}
      </div>
    </div>
  );
}
