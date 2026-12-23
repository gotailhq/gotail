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
    { name: "name", label: "Name", kind: "text", value: "writers", required: true },
    { name: "display_name", label: "Label", kind: "text", value: "Writers" },
  ],
  permissions: {
    field: { name: "permissions", label: "What this group may do", kind: "checkbox" },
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
      expect(row.getByRole("button", { name: `Edit ${label}` })).toBeEnabled();
      expect(row.getByRole("button", { name: "Delete" })).toBeEnabled();
    }
    expect(screen.getByRole("button", { name: "New group" })).toBeEnabled();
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
      await user.click(within((await screen.findByText(label)).closest("tr")!).getByRole("button", { name: "Delete" }));
      const dialog = await screen.findByRole("alertdialog", { name: `Delete ${label}?` });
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
    const sent = answer("put", "/roles/writers", ({ body }) => ((selected = body.permissions), stored()));
    const user = await openAdmin("/settings/groups/writers");

    expect(await screen.findByLabelText(/^Name/)).toHaveValue("writers");
    expect(screen.getAllByRole("checkbox")).toHaveLength(4 + 2);
    for (const section of ["Pages", "Users"]) expect(screen.getByRole("heading", { name: new RegExp(section) })).toBeInTheDocument();
    expect(box(/See the page tree and open pages\./)).toBeChecked();
    expect(box(/page:approve/)).not.toBeChecked();
    expect(box(/user:grant/)).toBeDisabled();
    expect(screen.queryByText("What this group may do")).not.toBeInTheDocument();
    expect(screen.getByText("1 of 4 permissions selected.")).toBeInTheDocument();
    expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument();

    await user.click(box(/page:approve/));
    expect(box(/page:approve/)).toBeChecked();
    expect(screen.getByText("2 of 4 permissions selected.")).toBeInTheDocument();
    expect(screen.getByText("Unsaved edits")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Group saved")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument());
    expect(box(/page:approve/)).toBeChecked();
    expect(sent.map((r) => r.body)).toEqual([{ name: "writers", display_name: "Writers", permissions: ["page:view", "page:approve"] }]);
  });

  it("is not marked as edited once a box is back where it was", async () => {
    answer("get", "/roles/writers", form());
    const user = await openAdmin("/settings/groups/writers");
    await screen.findByText("1 of 4 permissions selected.");
    await user.click(box(/page:view/));
    expect(screen.getByText("Unsaved edits")).toBeInTheDocument();
    await user.click(box(/page:view/));
    expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument();
  });

  it("ticks a whole section, without what the account may not grant", async () => {
    answer("get", "/roles", { roles: [] });
    answer("get", "/roles/new", form({ name: "", fields: [{ name: "name", label: "Name", kind: "text", required: true }], permissions: { ...form().permissions, selected: [] } }));
    const sent = answer("post", "/roles", form({ name: "team", label: "Team" }), 201);
    answer("get", "/roles/team", form({ name: "team", label: "Team" }));
    const user = await openAdmin("/settings/groups/new");
    await screen.findByText("0 of 4 permissions selected.");

    const [, users] = screen.getAllByRole("checkbox", { name: "Select all" });
    await user.click(users);
    expect(screen.getByText("1 of 4 permissions selected.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Create group" }));
    expect(await screen.findByText("Name is required.")).toBeInTheDocument();
    await user.type(screen.getByLabelText(/^Name/), " team ");
    await user.click(screen.getByRole("button", { name: "Create group" }));
    expect(await screen.findByText("Group “Team” created")).toBeInTheDocument();
    await waitFor(() => expect(currentPath()).toBe("/settings/groups/team"));
    expect(sent.map((r) => r.body)).toEqual([{ name: "team", permissions: ["user:manage"] }]);
  });
});
