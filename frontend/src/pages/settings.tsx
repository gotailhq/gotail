// Settings is the project configuration screen. It has three parts, in order:
//
//  1. the sections the admin itself contributes — Sites and Groups — side by
//     side on one line, each a card with a one-line explanation and its actions;
//  2. the project's own setting types, one editable row each (Wagtail-style
//     singletons: no list, create or delete screen);
//  3. nothing else — registered types that claim their own sidebar entry are
//     listed in the sidebar instead of here.

import { useEffect, useState, type ReactNode } from "react";
import { Card, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { SettingsSection } from "../types";
import { ActionButton, EmptyState, ErrorBanner, IconLink, LinkButton, MutedText, PageHeader, SectionTitle, TableSurface } from "../ui";
import { GlobeIcon, GroupsIcon, HistoryIcon, PencilIcon, PlusIcon, SettingsIcon } from "../icons";
import { useDocumentTitle } from "../hooks";

type SettingsData = {
  locales: string;
  show_sites: boolean;
  show_groups: boolean;
  show_audit: boolean;
  items: SettingsSection[];
};

// One card of the section row: a title, the sentence that explains it, and the
// actions that open it. The icon is rendered twice on purpose — muted in the
// heading, and again inside the filled button, where it must inherit the
// button's own (light) foreground instead of the heading's muted color.
function SectionCard({
  title,
  icon,
  description,
  primaryTo,
  primaryLabel,
  secondaryTo,
  secondaryLabel,
}: {
  title: string;
  icon: ReactNode;
  description: string;
  primaryTo: string;
  primaryLabel: string;
  secondaryTo: string;
  secondaryLabel: string;
}) {
  return (
    <Card className="h-full">
      <Card.Header>
        <SectionTitle>
          <span className="flex items-center gap-2">
            <span className="text-muted">{icon}</span>
            {title}
          </span>
        </SectionTitle>
      </Card.Header>
      <Card.Content className="flex flex-1 flex-col gap-3">
        <p className="text-sm text-muted">{description}</p>
        <div className="mt-auto flex flex-wrap gap-2">
          <ActionButton to={primaryTo} icon={icon}>
            {primaryLabel}
          </ActionButton>
          <ActionButton to={secondaryTo} variant="outline" icon={<PlusIcon className="size-4" />}>
            {secondaryLabel}
          </ActionButton>
        </div>
      </Card.Content>
    </Card>
  );
}

export function SettingsPage() {
  const [data, setData] = useState<SettingsData | null>(null);
  const [error, setError] = useState("");
  useDocumentTitle("Settings");

  useEffect(() => {
    api
      .get<SettingsData>("/settings")
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
  }, []);

  // Site management and groups sit on one line; a user who may not open
  // Settings at all sees neither.
  const sections = [
    data?.show_sites && (
      <SectionCard
        key="sites"
        title="Sites"
        icon={<GlobeIcon className="size-4" />}
        description="Each site maps a hostname to the page that serves / for that host. Exact hostnames win over the default site."
        primaryTo="/settings/sites"
        primaryLabel="Manage sites"
        secondaryTo="/settings/sites/new"
        secondaryLabel="Add site"
      />
    ),
    data?.show_groups && (
      <SectionCard
        key="groups"
        title="Groups"
        icon={<GroupsIcon className="size-4" />}
        description="A group is a named set of permissions. Every account is assigned one, and it decides which parts of the admin it can open and change."
        primaryTo="/settings/groups"
        primaryLabel="Manage groups"
        secondaryTo="/settings/groups/new"
        secondaryLabel="Add group"
      />
    ),
  ].filter(Boolean);

  // Everything the project registered with app.RegisterSetting; the built-in
  // Sites and Groups screens are the cards above.
  const builtIn = new Set(["sites", "groups"]);
  const types = (data?.items ?? []).filter((s) => !builtIn.has(s.key));

  return (
    <div>
      <PageHeader title="Settings" description="Project configuration: sites, groups and editable setting types." />

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

      <div className="max-w-5xl space-y-6">
        {sections.length > 0 && (
          <div className="grid gap-4 sm:grid-cols-2">
            {sections}
          </div>
        )}

        {data && types.length === 0 && (
          <EmptyState
            icon={<SettingsIcon className="size-5" />}
            title="No setting types registered"
            description="Setting types are declared in the project's Go code with app.RegisterSetting, then managed here."
          />
        )}

        {types.length > 0 && (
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
                      {types.map((t) => (
                        <Table.Row key={t.key}>
                          <Table.Cell>
                            <span className="flex items-center gap-2">
                              {t.icon === null ? (
                                <SettingsIcon className="size-4 shrink-0 text-muted" />
                              ) : t.icon ? (
                                <img src={t.icon} alt="" className="size-4 shrink-0" />
                              ) : null}
                              <LinkButton to={t.url} className="font-medium">
                                {t.label}
                              </LinkButton>
                            </span>
                            {t.description && <MutedText className="mt-1 block text-xs">{t.description}</MutedText>}
                          </Table.Cell>
                          <Table.Cell className="font-mono text-xs text-muted">{t.key}</Table.Cell>
                          <Table.Cell style={{ textAlign: "right" }}>
                            <IconLink to={t.url} label={`Edit ${t.label}`} icon={<PencilIcon className="size-4" />} />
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

        {data?.show_audit && (
          <Card>
            <Card.Header>
              <SectionTitle>
                <span className="flex items-center gap-2">
                  <HistoryIcon className="size-4" />
                  Audit log
                </span>
              </SectionTitle>
            </Card.Header>
            <Card.Content className="space-y-3">
              <p className="text-sm text-muted">
                Everything that changed in the admin: content, accounts, groups and settings, with who did it, when, and from
                which address. Refused attempts are recorded too. The log is read-only.
              </p>
              <div className="flex flex-wrap gap-2">
                <ActionButton to="/audit" icon={<HistoryIcon className="size-4" />}>
                  Open the audit log
                </ActionButton>
              </div>
            </Card.Content>
          </Card>
        )}
      </div>
    </div>
  );
}
