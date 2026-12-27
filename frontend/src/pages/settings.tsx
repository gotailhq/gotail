import type { ReactNode } from "react";
import { useSettingTypes } from "../blocks/chooserdata";
import { CardGrid, LinkCard, typeIcon } from "../cards";
import { useDocumentTitle, useFailure } from "../hooks";
import { GlobeIcon, GroupsIcon, HistoryIcon, LinkIcon, SettingsIcon, TrashIcon } from "../icons";
import { useApiQuery } from "../query";
import { FailureBanner, PageHeader } from "../ui";

const SECTIONS: [name: string, to: string, title: string, icon: ReactNode, text: string][] = [
  ["sites", "/settings/sites", "Sites", <GlobeIcon className="size-4" />, "Which address shows which part of the page tree."],
  ["groups", "/settings/groups", "Groups", <GroupsIcon className="size-4" />, "What the accounts of the team may open and change."],
  ["redirects", "/settings/redirects", "Redirects", <LinkIcon className="size-4" />, "Old addresses, and where their visitors are sent now."],
  ["trash", "/trash", "Trash bin", <TrashIcon className="size-4" />, "What was deleted, and can still be restored."],
  ["audit", "/audit", "Audit log", <HistoryIcon className="size-4" />, "Who changed what in the admin, and when."],
];

export function SettingsPage() {
  useDocumentTitle("Settings");
  const { data, error, refetch } = useApiQuery<{ version?: string; [section: string]: unknown }>("/settings");
  const failure = useFailure(error, "Failed to load settings");
  const types = useSettingTypes().filter((t) => !t.direct);
  const sections = SECTIONS.filter(([name]) => data?.[name]);
  return (
    <div>
      <PageHeader title="Settings" description="What applies to the whole site, and who may use the admin." />
      <FailureBanner failure={failure} retry={refetch} />
      {types.length > 0 && (
        <CardGrid title="General">
          {types.map((t) => (
            <LinkCard key={t.table} to={`/settings/${t.table}`} icon={typeIcon(t.icon, <SettingsIcon className="size-4" />)} title={t.display_name}>
              {t.description}
            </LinkCard>
          ))}
        </CardGrid>
      )}
      {sections.length > 0 && (
        <CardGrid title={types.length > 0 ? "Administration" : undefined}>
          {sections.map(([name, to, title, icon, text]) => (
            <LinkCard key={name} to={to} icon={icon} title={title}>
              {text}
            </LinkCard>
          ))}
        </CardGrid>
      )}
      {data?.version && <p className="text-xs text-muted">GoTail {data.version}</p>}
    </div>
  );
}
