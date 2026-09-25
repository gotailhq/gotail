// Settings is the project configuration screen. It has three parts, in order:
//
//  1. the sections the admin itself contributes — Sites and Groups — side by
//     side on one line, each a card with a one-line explanation and its actions;
//  2. the project's own setting types, one editable row each (Wagtail-style
//     singletons: no list, create or delete screen);
//  3. the read-only-ish sections — the audit log and redirects — below that,
//     as two cards of the same shape, because neither is about a hostname or a
//     permission the way the row above is.
//
// Nothing else: registered types that claim their own sidebar entry are listed
// in the sidebar instead of here.

import { useState, type ReactNode } from "react";
import { Card, Table } from "@heroui/react";
import { ApiError } from "../api";
import { useApiQuery } from "../query";
import type { SettingsSection } from "../types";
import { ActionButton, EmptyState, ErrorBanner, IconLink, LinkButton, MutedText, PageHeader, SectionTitle, TableSurface } from "../ui";
import { GlobeIcon, GroupsIcon, HistoryIcon, LinkIcon, PencilIcon, PlusIcon, SettingsIcon } from "../icons";
import { useDocumentTitle } from "../hooks";

type SettingsData = {
  locales: string;
  show_sites: boolean;
  show_groups: boolean;
  show_audit: boolean;
  // Absent when the project turned redirects off, which the API reports by
  // leaving the flag out: no card, because every screen behind it would 404.
  show_redirects?: boolean;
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
  useDocumentTitle("Settings");

  // One cached answer for the settings screen (see query.tsx): the overview and
  // every setting form read /settings, and a save revalidates the whole prefix.
  const { data, error, refetch } = useApiQuery<SettingsData>("/settings");
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const failed = error ? (error instanceof ApiError ? error.message : "Failed to load settings") : "";
  const message = failed === dismissed ? "" : failed;

  // The admin's own sections sit on one line — as many of them as the project
  // has turned on, and as the signed-in user may open Settings at all.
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

  // Everything the project registered with app.RegisterSetting. The built-in
  // screens are cards, not rows: the API lists them in the same array, so they
  // are filtered back out here.
  const builtIn = new Set(["sites", "groups", "redirects"]);
  const types = (data?.items ?? []).filter((s) => !builtIn.has(s.key));

  return (
    <div>
      <PageHeader title="Settings" description="Project configuration: sites, groups, redirects and editable setting types." />

      {message && (
        <ErrorBanner onDismiss={() => setDismissed(message)}>
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}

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

        {/* The audit log and redirects share a row: both are sections you open
            and read rather than hostnames or permissions to manage, and both
            disappear when the project turns them off. */}
        {(data?.show_audit || data?.show_redirects) && (
          <div className="grid items-start gap-4 sm:grid-cols-2">
            {data?.show_audit && (
              <Card key="audit" className="h-full">
                <Card.Header>
                  <SectionTitle>
                    <span className="flex items-center gap-2">
                      <span className="text-muted">
                        <HistoryIcon className="size-4" />
                      </span>
                      Audit log
                    </span>
                  </SectionTitle>
                </Card.Header>
                <Card.Content className="flex flex-1 flex-col gap-3">
                  <p className="text-sm text-muted">
                    Everything that changed in the admin: content, accounts, groups and settings, with who did it, when, and from
                    which address. Refused attempts are recorded too. The log is read-only.
                  </p>
                  <div className="mt-auto flex flex-wrap gap-2">
                    <ActionButton to="/audit" icon={<HistoryIcon className="size-4" />}>
                      Open the audit log
                    </ActionButton>
                  </div>
                </Card.Content>
              </Card>
            )}

            {data?.show_redirects && (
              <Card key="redirects" className="h-full">
                <Card.Header>
                  <SectionTitle>
                    <span className="flex items-center gap-2">
                      <span className="text-muted">
                        <LinkIcon className="size-4" />
                      </span>
                      Redirects
                    </span>
                  </SectionTitle>
                </Card.Header>
                <Card.Content className="flex flex-1 flex-col gap-3">
                  <p className="text-sm text-muted">
                    An old path, and where a visitor to it is sent now: to a page, which keeps working when that page moves
                    again, or to a URL. Redirects are added by hand, so every one of them is there on purpose.
                  </p>
                  <div className="mt-auto flex flex-wrap gap-2">
                    <ActionButton to="/settings/redirects" icon={<LinkIcon className="size-4" />}>
                      Manage redirects
                    </ActionButton>
                    <ActionButton to="/settings/redirects/new" variant="outline" icon={<PlusIcon className="size-4" />}>
                      Add redirect
                    </ActionButton>
                  </div>
                </Card.Content>
              </Card>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
