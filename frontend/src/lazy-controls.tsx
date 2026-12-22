// The date and number controls, loaded on demand: they are heavy, because of react-aria's
// calendar and locale data, and most screens do not use them.

import { Suspense, lazy, type ComponentProps, type ReactNode } from "react";

export type { DayRange } from "./shared-controls";

export const load = () => import("./shared-controls");
const NumberControlLazy = lazy(async () => ({ default: (await load()).NumberControl }));
const DateControlLazy = lazy(async () => ({ default: (await load()).DateControl }));
const DateRangeControlLazy = lazy(async () => ({ default: (await load()).DateRangeControl }));

function Loading() {
  return <div className="mt-1 h-10 animate-pulse rounded-lg bg-surface-secondary" aria-hidden="true" />;
}

function boundary(children: ReactNode) {
  return <Suspense fallback={<Loading />}>{children}</Suspense>;
}

export function NumberControl(props: ComponentProps<typeof NumberControlLazy>) {
  return boundary(<NumberControlLazy {...props} />);
}

export function DateControl(props: ComponentProps<typeof DateControlLazy>) {
  return boundary(<DateControlLazy {...props} />);
}

export function DateRangeControl(props: ComponentProps<typeof DateRangeControlLazy>) {
  return boundary(<DateRangeControlLazy {...props} />);
}
