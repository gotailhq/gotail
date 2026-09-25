// The one leaf worth loading on demand.
//
// The date and number controls are, by themselves, most of the admin's
// third-party weight: they bring react-aria's calendar, date-field and
// number-field machinery, each with a locale bundle per language (~190 kB
// unminified, ~60 kB gzipped). No dashboard, list, settings or account screen
// renders one, so shipping that inside the bundle would be paying for it on
// every page to use it on a few.
//
// So the controls are fetched the first time a screen renders a date, a time or
// a bounded number, and from the browser's cache after that (the assets are
// versioned and immutable — see web.go). Until then each shows a placeholder the
// height of the control, so the form does not jump when it arrives.
//
// This is deliberately *not* how the screens themselves are treated: a screen is
// a few kB, where a request costs more than the bytes it saves (see router.tsx).

import { Suspense, lazy, type ComponentProps, type ReactNode } from "react";

// The type a caller needs alongside a control (the audit log's date range).
export type { DayRange } from "./shared-controls";

const load = () => import("./shared-controls");
const NumberControlLazy = lazy(async () => ({ default: (await load()).NumberControl }));
const DateControlLazy = lazy(async () => ({ default: (await load()).DateControl }));
const DateRangeControlLazy = lazy(async () => ({ default: (await load()).DateRangeControl }));

// A placeholder the height of a text field: the fields around it are already
// usable while it loads.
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
