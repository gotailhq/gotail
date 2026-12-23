// The cards that lead from the overviews to a section.

import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { Card } from "@heroui/react";
import { count } from "./format";
import { ChevronRightIcon } from "./icons";
import type { TypeEntry } from "./types";
import { MutedText, SectionTitle } from "./ui";

export function typeIcon(icon: TypeEntry["icon"], fallback: ReactNode): ReactNode {
  if (icon === null) return fallback;
  return icon && <img src={icon} alt="" className="size-4 shrink-0" />;
}

export function CardGrid({ title, children }: { title?: string; children: ReactNode }) {
  return (
    <section className="mb-8">
      {title && <SectionTitle>{title}</SectionTitle>}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">{children}</div>
    </section>
  );
}

const linked = "block h-full rounded-[2rem] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus";

export function LinkCard({ to, icon, title, note, children }: { to: string; icon?: ReactNode; title: string; note?: ReactNode; children?: ReactNode }) {
  return (
    <Link to={to} className={linked}>
      <Card className="h-full transition-colors hover:bg-surface-hover">
        <Card.Content className="flex flex-row items-start gap-3">
          {icon && <span className="mt-1 shrink-0 text-muted">{icon}</span>}
          <span className="min-w-0 flex-1">
            <span className="flex flex-wrap items-baseline gap-x-2">
              <span className="font-medium">{title}</span>
              {note && <span className="text-xs text-muted">{note}</span>}
            </span>
            {children && <MutedText className="mt-0.5 block">{children}</MutedText>}
          </span>
          <ChevronRightIcon className="mt-1 size-4 shrink-0 text-muted" />
        </Card.Content>
      </Card>
    </Link>
  );
}

export function TypeCard({ type, to, fallback }: { type: TypeEntry; to: string; fallback: ReactNode }) {
  return (
    <LinkCard to={to} icon={typeIcon(type.icon, fallback)} title={type.display_name} note={type.count !== undefined && count(type.count, "entry", "entries")}>
      {type.description}
    </LinkCard>
  );
}

export function StatCard({ label, value, to, icon }: { label: string; value?: number; to: string; icon: ReactNode }) {
  return (
    <Link to={to} className={linked}>
      <Card className="h-full transition-colors hover:bg-surface-hover">
        <Card.Content className="flex flex-row items-center gap-3">
          <span className="grid size-10 shrink-0 place-items-center text-muted">{icon}</span>
          <span className="min-w-0">
            <span className="block text-2xl leading-tight font-semibold">{value ?? "–"}</span>
            <MutedText className="block truncate">{label}</MutedText>
          </span>
        </Card.Content>
      </Card>
    </Link>
  );
}
