import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";
import type { RoleRow } from "../types";

const group = (name: string, more: Partial<RoleRow> = {}): RoleRow => {
  const label = name[0].toUpperCase() + name.slice(1);
  return { name, display_name: label, label, description: "", is_built_in: true, user_count: 0, permission_count: 2, section_count: 2, sections: ["Pages", "Media"], ...more };
};

const permission = (key: string, label: string, more = {}) => ({ key, label, ...more });

const form = (more = {}) => ({
  name: "writers",
  display_name: "Writers",
  label: "Writers",
  description: "",
  is_built_in: false,
  user_count: 2,
  fields: [
    { name: "display_name", label: "Name", kind: "text", value: "Writers", required: true },
    { name: "name", label: "Identifier", kind: "text", value: "writers", required: true },
  ],
  permissions: {
    groups: [
      {
        name: "Pages",
        description: "The page tree.",
        permissions: [permission("page:view", "See the page tree and open pages."), permission("page:approve", "Approve pages.")],
      },
      {
        name: "Users",
        description: "",
        permissions: [permission("user:manage", "Manage accounts."), permission("user:grant", "Hand out groups.", { unavailable: true })],
      },
    ],
    selected: ["page:view"],
  },
  ...more,
});

const box = (name: string | RegExp) => screen.getByRole("checkbox", { name });

describe("the groups list", () => {
  it("says what each group is, and offers to edit and delete every one", async () => {
    answer("get", "/roles", {
      roles: [
        group("admin", { user_count: 1, permission_count: 22, sections: ["Pages", "Snippets", "Media", "Users"] }),
        group("editor", { user_count: 3 }),
        group("writers", { is_built_in: false, permission_count: 0, sections: [] }),
      ],
    });
    await openAdmin("/settings/groups");
    await screen.findByText("Admin");
    for (const [label, ...texts] of [
      ["Admin", "22 permissions across 4 sections", "1"],
      ["Editor", "Pages · Media", "3"],
      ["Writers", "No access", "—"],
    ]) {
      const row = within(screen.getByText(label).closest("tr")!);
      for (const text of texts) expect(row.getByText(text)).toBeInTheDocument();
      expect(row.getByRole("link", { name: `Edit ${label}` })).toBeEnabled();
      expect(row.getByRole("button", { name: `Delete: ${label}` })).toBeEnabled();
    }
    expect(screen.getByRole("link", { name: "New group" })).toBeEnabled();
  });

  it("deletes a group after a question, and says why one cannot go", async () => {
    let roles = [group("editor"), group("viewer")];
    answer("get", "/roles", () => ({ roles }));
    answer("delete", "/roles/editor", { error: "3 accounts are in this group." }, 400);
    answer("delete", "/roles/viewer", () => {
      roles = [group("editor")];
      return new Response(null, { status: 204 });
    });
    const user = await openAdmin("/settings/groups");
    const remove = async (label: string) => {
      await user.click(within((await screen.findByText(label)).closest("tr")!).getByRole("button", { name: `Delete: ${label}` }));
      const dialog = await screen.findByRole("alertdialog", { name: `Delete “${label}”?` });
      await user.click(within(dialog).getByRole("button", { name: "Delete" }));
      return dialog;
    };

    const refused = await remove("Editor");
    expect(await within(refused).findByText("3 accounts are in this group.")).toBeInTheDocument();
    await user.click(within(refused).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(refused).not.toBeInTheDocument());

    await remove("Viewer");
    expect(await screen.findByText("Group deleted")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Viewer")).not.toBeInTheDocument());
    expect(screen.getByText("Editor")).toBeInTheDocument();
  });
});

describe("the group form", () => {
  it("has a box for every permission, and saves the ones that are ticked", async () => {
    let selected = ["page:view"];
    const stored = () => form({ permissions: { ...form().permissions, selected } });
    answer("get", "/roles/writers", stored);
    const sent = answer("put", "/roles/writers", () => ((selected = ["page:view", "page:approve"]), stored()));
    const user = await openAdmin("/settings/groups/writers");

    expect(await screen.findByLabelText(/^Name/)).toHaveValue("Writers");
    expect(screen.getAllByRole("checkbox")).toHaveLength(4 + 2);
    for (const section of ["Pages", "Users"]) expect(screen.getByRole("heading", { name: new RegExp(section) })).toBeInTheDocument();
    expect(box(/See the page tree and open pages\./)).toBeChecked();
    expect(box("Approve pages.")).not.toBeChecked();
    expect(box("Hand out groups.")).toBeDisabled();
    expect(screen.getByText("1 of 4 permissions selected.")).toBeInTheDocument();
    expect(screen.getByText("Unsaved edits")).not.toBeVisible();

    await user.click(box("Approve pages."));
    expect(box("Approve pages.")).toBeChecked();
    expect(screen.getByText("2 of 4 permissions selected.")).toBeInTheDocument();
    expect(screen.getByText("Unsaved edits")).toBeVisible();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Group saved")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("Unsaved edits")).not.toBeVisible());
    expect(box("Approve pages.")).toBeChecked();
    expect(sent.map((r) => r.body)).toEqual([{ ticked: { "page:approve": true } }]);
  });

  it("leaves a box alone that somebody else has unticked since the last save", async () => {
    let selected = ["page:view", "page:approve"];
    const stored = () => form({ permissions: { ...form().permissions, selected } });
    answer("get", "/roles/writers", form());
    answer("put", "/roles/writers", stored);
    const user = await openAdmin("/settings/groups/writers");
    await user.click(await screen.findByRole("checkbox", { name: "Approve pages." }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Group saved");
    answer("get", "/roles/writers", stored);
    selected = ["page:view"];
    await user.type(screen.getByLabelText(/^Name/), "!");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(box("Approve pages.")).not.toBeChecked());
    expect(screen.getByText("Unsaved edits")).not.toBeVisible();
  });

  it("ticks what a permission needs, and unticks what needs it", async () => {
    answer("get", "/roles/writers", form({ permissions: { ...form().permissions, selected: [] } }));
    const user = await openAdmin("/settings/groups/writers");
    await user.click(await screen.findByRole("checkbox", { name: "Approve pages." }));
    expect(box("See the page tree and open pages.")).toBeChecked();
    await user.click(box("See the page tree and open pages."));
    expect(box("Approve pages.")).not.toBeChecked();
    expect(screen.getByText("0 of 4 permissions selected.")).toBeInTheDocument();
  });

  it("is not marked as edited once a box is back where it was", async () => {
    answer("get", "/roles/writers", form());
    const user = await openAdmin("/settings/groups/writers");
    await screen.findByText("1 of 4 permissions selected.");
    await user.click(box("Approve pages."));
    expect(screen.getByText("Unsaved edits")).toBeVisible();
    await user.click(box("Approve pages."));
    expect(screen.getByText("Unsaved edits")).not.toBeVisible();
  });

  it("ticks a whole section, without what the account may not grant", async () => {
    answer("get", "/roles", { roles: [] });
    answer("get", "/roles/new", form({ name: "", fields: form().fields.map((f) => ({ ...f, value: "" })), permissions: { ...form().permissions, selected: [] } }));
    const sent = answer("post", "/roles", form({ name: "team", label: "Team" }), 201);
    answer("get", "/roles/team", form({ name: "team", label: "Team" }));
    const user = await openAdmin("/settings/groups/new");
    await screen.findByText("0 of 4 permissions selected.");

    await user.click(screen.getByRole("checkbox", { name: "Select all: Users" }));
    expect(screen.getByText("1 of 4 permissions selected.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Create group" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Name and identifier are required.");
    await user.type(screen.getByLabelText(/^Name/), "Team");
    await user.click(screen.getByRole("button", { name: "Create group" }));
    expect(await screen.findByText("Group “Team” created")).toBeInTheDocument();
    await waitFor(() => expect(currentPath()).toBe("/settings/groups/team"));
    expect(sent.map((r) => r.body)).toEqual([{ name: "team", display_name: "Team", permissions: ["user:manage"] }]);
  });
});

it("a save that changes the address of a group locks the form, and any other does not", async () => {
  answer("get", "/roles/writers", form());
  answer("get", "/roles/authors", form({ name: "authors" }));
  let go = () => {};
  answer("put", "/roles/writers", async ({ body }) => (await new Promise<void>((open) => (go = open)), Response.json(form(body))));
  const user = await openAdmin("/settings/groups/writers");
  await user.type(await screen.findByLabelText(/^Name/), "!");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(box("Approve pages.").closest("[inert]")).toBeNull();
  go();
  await screen.findByText("Group saved");

  await user.type(screen.getByLabelText(/^Identifier/), "2");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(box("Approve pages.").closest("[inert]")).not.toBeNull());
  expect(screen.getByLabelText(/^Name/).closest("[inert]")).not.toBeNull();
  answer("get", "/roles/writers2", form({ name: "writers2" }));
  go();
  await waitFor(() => expect(currentPath()).toBe("/settings/groups/writers2"));
});
