import { act, render } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { App } from "../src/app";
import type { User } from "../src/auth";
import { router } from "../src/router";
import { signedIn } from "./server";

// openAdmin shows the whole admin at a path, to user or to a superuser.
export async function openAdmin(path: string, user?: User | null | "away") {
  signedIn(user);
  await act(() => router.navigate(path));
  render(<App />);
  return userEvent.setup();
}

export const currentPath = () => router.state.location.pathname.replace(/^\/admin/, "") || "/";
