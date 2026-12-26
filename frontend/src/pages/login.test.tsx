import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer, signedIn, superuser } from "../../test/server";
import { siteAddress } from "./login";

const dashboard = () => answer("get", "/dashboard", { stats: [], recent_pages: [], activity: [] });

describe("the sign-in screen", () => {
  it("signs in and goes back to the page that was asked for", async () => {
    const sent = answer("post", "/login", () => {
      signedIn();
      return { user: superuser };
    });
    const user = await openAdmin("/pages", null);
    answer("get", "/pages", { rows: [], total: 0 });

    await user.type(await screen.findByLabelText("Email"), "admin@example.com");
    await user.type(screen.getByLabelText("Password"), "secret123");
    await user.click(screen.getByRole("button", { name: "Sign in" }));

    await waitFor(() => expect(currentPath()).toBe("/pages"));
    expect(sent[0].body).toEqual({ email: "admin@example.com", password: "secret123", remember: "1" });
  });

  it("says why it refused", async () => {
    answer("post", "/login", { error: "Wrong email or password" }, 401);
    const user = await openAdmin("/login", null);

    await user.type(await screen.findByLabelText("Email"), "a@example.com");
    await user.type(screen.getByLabelText("Password"), "nope");
    await user.click(screen.getByRole("button", { name: "Sign in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong email or password");
    expect(currentPath()).toBe("/login");
  });

  it("sends somebody who is signed in away", async () => {
    dashboard();
    await openAdmin("/login");
    await waitFor(() => expect(currentPath()).toBe("/"));
  });
});

const here = window.location.origin;

it.each([
  ["?next=/archive", here + "/archive"],
  ["?next=%2Farchive%3Fpage%3D2%23old", here + "/archive?page=2#old"],
  ["?next=/.//evil.example/", here + "//evil.example/"],
  ["?next=/x/..//evil.example/", here + "//evil.example/"],
  ["?next=https://evil.example/", ""],
  ["?next=//evil.example/", ""],
  ["?next=/%5Cevil.example/", ""],
  ["?next=javascript:alert(1)", ""],
  ["?next=http://[", ""],
  ["", ""],
])("leads back to the site with %s", (search, want) => {
  expect(siteAddress(search)).toBe(want);
});
