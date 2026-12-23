import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const ada = { id: 1, email: "admin@example.com", name: "Ada Admin", is_active: true, is_superuser: true };
const bob = { id: 2, email: "bob@example.com", name: "", role: "editor", role_label: "Editor", is_active: false, is_superuser: false };
const fields = [
  { name: "email", label: "Email", kind: "email", value: "", required: true },
  { name: "first_name", label: "First name", kind: "text", value: "" },
  { name: "last_name", label: "Last name", kind: "text", value: "" },
  { name: "password", label: "Password", kind: "password" },
];

describe("the users list", () => {
  it("shows who may do what, and leads to the groups", async () => {
    answer("get", "/users", { users: [ada, bob, { ...bob, id: 3, email: "cy@example.com", role: "", role_label: "", is_active: true }], total: 3 });
    answer("get", "/roles", { roles: [] });
    const user = await openAdmin("/users");
    await screen.findByRole("link", { name: "admin@example.com" });
    for (const [email, ...texts] of [
      ["admin@example.com", "(you)", "Ada Admin", "Superuser", "Active"],
      ["bob@example.com", "Editor", "Inactive"],
      ["cy@example.com", "No group", "Active"],
    ]) {
      const row = within(screen.getByRole("link", { name: email }).closest("tr")!);
      for (const text of texts) expect(row.getByText(text)).toBeInTheDocument();
    }
    await user.click(screen.getByRole("link", { name: "Settings → Groups" }));
    await waitFor(() => expect(currentPath()).toBe("/settings/groups"));
  });

  it("is searched by the server, a page at a time", async () => {
    const asked = answer("get", "/users", ({ query }) => (query.includes("q=bob") ? { users: [bob], total: 1 } : { users: [ada], total: 45 }));
    const user = await openAdmin("/users");
    expect(await screen.findByText("45 users")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "3" }));
    await waitFor(() => expect(asked.at(-1)!.query).toContain("page=3"));

    await user.type(screen.getByRole("searchbox"), "bob");
    expect(await screen.findByRole("link", { name: "bob@example.com" })).toBeInTheDocument();
    expect(screen.getByText("1 user found")).toBeInTheDocument();
    expect(asked.at(-1)!.query).toContain("page=1");
  });
});

describe("the browser's saved login", () => {
  it.each([
    ["/users/new", "Create user"],
    ["/users/2", "Save"],
  ])("is not filled in on %s, where a save would give it to another account", async (path, save) => {
    answer("get", path, { user: { ...bob, is_self: false, can_edit: true }, fields });
    await openAdmin(path);
    await screen.findByRole("button", { name: save });
    expect(screen.getByLabelText("Password")).toHaveAttribute("autocomplete", "new-password");
    for (const name of [/^Email/, "First name", "Last name"]) expect(screen.getByLabelText(name)).toHaveAttribute("autocomplete", "off");
  });

  it("is filled in on the sign-in screen", async () => {
    await openAdmin("/login", null);
    expect(await screen.findByLabelText("Password")).toHaveAttribute("autocomplete", "current-password");
  });
});

it("a new account needs an email and a password, and opens once it is made", async () => {
  answer("get", "/users/new", { fields });
  answer("get", "/users/9", { user: { ...bob, id: 9, is_self: false, can_edit: true }, fields });
  const sent = answer("post", "/users", { id: 9 }, 201);
  const user = await openAdmin("/users/new");
  await user.type(await screen.findByLabelText(/^Email/), "new@example.com");
  await user.click(screen.getByRole("button", { name: "Create user" }));
  expect(await screen.findByText("Email and password are required.")).toBeInTheDocument();

  await user.type(screen.getByLabelText("Password"), "long-enough");
  await user.click(screen.getByRole("button", { name: "Create user" }));
  expect(await screen.findByText("new@example.com can now sign in")).toBeInTheDocument();
  await waitFor(() => expect(currentPath()).toBe("/users/9"));
  expect(sent.map((r) => r.body)).toEqual([{ email: "new@example.com", first_name: "", last_name: "", password: "long-enough" }]);
});
