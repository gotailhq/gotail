// The top of the dashboard: a greeting and the day, both by the clock of the account.

import type { ReactNode } from "react";
import { useAuth } from "./auth";
import { formatDay } from "./format";
import { useClock } from "./hooks";
import { PageHeader } from "./ui";
import { wallTime } from "./zone";

function greeting(hour: number, name = "") {
  const to = name && `, ${name}`;
  if (hour < 5) return `Working late${to}?`;
  return `Good ${hour < 12 ? "morning" : hour < 18 ? "afternoon" : "evening"}${to}`;
}

export function Greeting({ children }: { children?: ReactNode }) {
  const { user } = useAuth();
  const now = useClock(() => wallTime(new Date()).slice(0, 13)); // "2026-12-27T14"
  return (
    <PageHeader
      title={
        <>
          <span className="sr-only">Dashboard.</span> {greeting(Number(now.slice(11)), user?.first_name)}
        </>
      }
      description={formatDay(new Date())}
    >
      {children}
    </PageHeader>
  );
}
