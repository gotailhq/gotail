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

beforeAll(() => server.listen({ onUnhandledFrame: "error" }));
afterEach(() => {
  cleanup();
  toast.clear();
  queryClient.clear();
  server.resetHandlers();
});
afterAll(() => server.close());
