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
  expect(await screen.findByRole("alert")).toHaveTextContent("Password is required.");
  expect(screen.getByLabelText("Password")).toHaveFocus();

  await user.type(screen.getByLabelText("Password"), "long-enough");
  await user.click(screen.getByRole("button", { name: "Create user" }));
  expect(await screen.findByText("new@example.com can now sign in")).toBeInTheDocument();
  await waitFor(() => expect(currentPath()).toBe("/users/9"));
  expect(sent.map((r) => r.body)).toEqual([{ email: "new@example.com", first_name: "", last_name: "", password: "long-enough" }]);
});

it("does not say that an inactive account can sign in", async () => {
  answer("get", "/users/new", { fields: [...fields, { name: "is_active", label: "Account is active", kind: "checkbox", checked: true }] });
  answer("get", "/users/9", { user: { ...bob, id: 9, is_self: false, can_edit: true }, fields });
  answer("post", "/users", { id: 9 }, 201);
  const user = await openAdmin("/users/new");
  await user.type(await screen.findByLabelText(/^Email/), "new@example.com");
  await user.type(screen.getByLabelText("Password"), "long-enough");
  await user.click(screen.getByRole("switch", { name: "Account is active" }));
  await user.click(screen.getByRole("button", { name: "Create user" }));
  expect(await screen.findByText("new@example.com was created, and cannot sign in yet")).toBeInTheDocument();
});

it("the sidebar shows a new name of the own account at once", async () => {
  let first_name = "Ada";
  answer("get", "/users/1", () => ({ user: { ...ada, is_self: true, can_edit: true }, fields: [{ name: "first_name", label: "First name", kind: "text", value: first_name }] }));
  answer("put", "/users/1", ({ body }) => {
    first_name = body.first_name;
    return {};
  });
  const user = await openAdmin("/users/1");
  answer("get", "/me", () => ({ user: { ...ada, first_name, last_name: "Admin" }, site_name: "Test site" }));
  const name = await screen.findByLabelText("First name");
  await user.clear(name);
  await user.type(name, "Grace");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Grace Admin")).toBeInTheDocument();
});

it("somebody who has left the form is not taken to the new record", async () => {
  answer("get", "/users/new", { fields });
  answer("get", "/documents", { documents: [], total: 0 });
  let go = () => {};
  const gate = new Promise<void>((open) => (go = open));
  answer("post", "/users", async () => (await gate, Response.json({ id: 9 }, { status: 201 })));
  const user = await openAdmin("/users/new");
  await user.type(await screen.findByLabelText(/^Email/), "new@example.com");
  await user.type(screen.getByLabelText("Password"), "long-enough");
  await user.click(screen.getByRole("button", { name: "Create user" }));
  await user.click(screen.getByRole("link", { name: "Documents" }));
  await user.click(await screen.findByRole("button", { name: "Discard changes" }));
  await screen.findByText("No documents yet");
  go();
  expect(await screen.findByText("new@example.com can now sign in")).toBeInTheDocument();
  expect(currentPath()).toBe("/documents");
});

it("an account keeps what somebody else has changed since its form was opened", async () => {
  answer("get", "/users/2", {
    user: { ...bob, is_active: true, is_self: false, can_edit: true },
    fields: [
      { name: "first_name", label: "First name", kind: "text", value: "Bob" },
      { name: "role", label: "Group", kind: "select", value: "editor", options: [{ value: "editor", label: "Editor" }, { value: "viewer", label: "Viewer" }] },
      { name: "is_active", label: "Active", kind: "checkbox", value: "1" },
    ],
  });
  const sent = answer("put", "/users/2", { user: bob });
  const user = await openAdmin("/users/2");
  await user.type(await screen.findByLabelText("First name"), "by");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(sent.map((r) => r.body)).toEqual([{ first_name: "Bobby" }]));
});
