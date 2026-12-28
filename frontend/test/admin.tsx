import { act, render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { App } from "../src/app";
import type { User } from "../src/auth";
import { router } from "../src/router";
import { signedIn } from "./server";

// openAdmin shows the whole admin at a path, to user or to a superuser. more is what else /me answers.
export async function openAdmin(path: string, user?: User | null | "away", more = {}) {
  signedIn(user, more);
  await act(() => router.navigate(path));
  render(<App />);
  return userEvent.setup();
}

export const currentPath = () => router.state.location.pathname.replace(/^\/admin/, "") || "/";
export const currentSearch = () => router.state.location.search;

// seen is the text on the screen, without what only a screen reader says.
export function seen(el: Element) {
  const copy = el.cloneNode(true) as Element;
  for (const hidden of copy.querySelectorAll(".sr-only")) hidden.remove();
  return copy.textContent;
}
