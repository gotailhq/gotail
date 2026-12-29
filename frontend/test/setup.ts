import "@testing-library/jest-dom/vitest";
import { toast } from "@heroui/react";
import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";
import { queryClient } from "../src/query";
import { server } from "./server";

configure({ asyncUtilTimeout: 5000 });

// jsdom lacks these, and HeroUI calls them.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
// Without motion a message is gone at once, and not still there in the next test.
window.matchMedia = (query) =>
  ({ matches: query.includes("reduced-motion"), media: query, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList;
Element.prototype.scrollIntoView ??= () => {};
window.scrollTo = () => {};
Element.prototype.getAnimations ??= () => [];
// Everything is near the window.
globalThis.IntersectionObserver ??= class {
  constructor(private tell: (seen: object[]) => void) {}
  observe(target: Element) {
    this.tell([{ target, isIntersecting: true }]);
  }
  unobserve() {}
  disconnect() {}
} as unknown as typeof IntersectionObserver;
// ProseMirror asks where a caret is, to scroll there.
Range.prototype.getClientRects ??= () => [] as unknown as DOMRectList;
Range.prototype.getBoundingClientRect ??= () => document.body.getBoundingClientRect();

beforeAll(() => server.listen({ onUnhandledFrame: "error" }));
afterEach(() => {
  cleanup();
  toast.clear();
  queryClient.clear();
  server.resetHandlers();
});
const wait = setTimeout; // a test may have replaced it
afterAll(async () => {
  await new Promise((done) => wait(done, 150)); // what the admin does a moment later still finds a page
  server.close();
});
