// A screen that is opened waits for what it asks for while it is drawn (askAlong), but not for long, and the one before
// it stays. React does so for a promise that is thrown in a transition, and the router and Start open screens in one.

import { startTransition, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigationType } from "react-router-dom";

const asked = new Map<string, { isOver: boolean; end: Promise<void> }>();
let isOpening = true;
let opened = "";
let since = 0;
// The first screen came by a link or an address, and not by Back or because it was loaded again.
let isFresh = (performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined)?.type === "navigate";

export const wasAsked = (key: string) => asked.has(key);

export function askAlong(key: string, load: () => Promise<unknown>) {
  if (!isOpening || asked.has(key)) return;
  const over = () => void (one.isOver = true);
  const one = { isOver: false, end: load().then(over, over) };
  asked.set(key, one);
}

export function useLoaded<T extends object>(key: string, isHere: T | undefined, load: () => Promise<T>) {
  const [part, setPart] = useState(isHere);
  const [failed, setFailed] = useState(false);
  if (!isHere) askAlong(key, load);
  useEffect(() => {
    if (!part) load().then(setPart, () => setFailed(true));
  }, [part]);
  return { part, failed };
}

export function waitForAnswers(limit = document.getElementById("picture") ? 3000 : 300) {
  const open = [...asked.values()].filter((one) => !one.isOver).map((one) => one.end);
  const left = since + limit - performance.now();
  if (!isOpening || open.length === 0 || left <= 0) return;
  throw Promise.race([Promise.all(open), new Promise((done) => left < Infinity && setTimeout(done, left))]);
}

function Wait({ isOn }: { isOn: boolean }) {
  if (isOn) waitForAnswers();
  return null;
}

// useIsBack is true for a screen that gets back to where one had scrolled, so everything has to be there at once.
export const useIsBack = () => useNavigationType() === "POP" && !isFresh;

export function Opening({ children }: { children: ReactNode }) {
  const { key } = useLocation();
  const shown = useRef("");
  if (shown.current !== key && opened !== key) [isOpening, opened, since] = [true, key, performance.now()];
  useEffect(() => {
    [shown.current, isOpening] = [key, false];
    asked.clear();
    return () => void (isFresh = false);
  }, [key]);
  useEffect(() => () => void ([isOpening, opened] = [true, ""]), []);
  return (
    <>
      {children}
      <Wait isOn={shown.current !== key} />
    </>
  );
}

export function Start({ children }: { children: ReactNode }) {
  const [isOn, turnOn] = useState(false);
  useEffect(() => startTransition(() => turnOn(true)), []);
  return <Suspense fallback={null}>{isOn && children}</Suspense>;
}
