// The controls for dates, numbers and time zones, loaded on demand: they are heavy, because of
// react-aria's calendar and locale data, and most screens do not use them.

import type { ComponentType } from "react";
import { useLoaded } from "./opening";
import { ErrorBanner } from "./ui";

type Controls = typeof import("./shared-controls");
let controls: Controls | undefined;
export const load = async () => (controls ??= await import("./shared-controls"));

const lazyControl = <P extends object>(pick: (all: Controls) => ComponentType<P>) =>
  function LazyControl(props: P) {
    const { part, failed } = useLoaded("controls", controls, load);
    if (failed) return <ErrorBanner>This field could not be loaded. Reload the page to try again.</ErrorBanner>;
    if (!part) return <div className="mt-1 h-10 animate-pulse rounded-lg bg-surface-secondary" aria-hidden="true" />;
    const Control = pick(part);
    return <Control {...props} />;
  };

export const NumberControl = lazyControl((all) => all.NumberControl);
export const DateControl = lazyControl((all) => all.DateControl);
export const DateRangeControl = lazyControl((all) => all.DateRangeControl);
export const ZoneControl = lazyControl((all) => all.ZoneControl);
