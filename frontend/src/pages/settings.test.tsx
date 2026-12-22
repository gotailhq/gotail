import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const items = [
  { key: "sites", label: "Sites", url: "/settings/sites", icon: null },
  { key: "groups", label: "Groups", url: "/settings/groups", icon: null },
  { key: "site_settings", label: "Site settings", description: "Name and logo.", url: "/settings/site_settings", icon: null },
];
const all = { locales: "en", show_sites: true, show_groups: true, show_audit: true, show_redirects: true, items };

describe("the settings screen", () => {
  it.each([
    ["Manage sites", "/settings/sites"],
    ["Manage groups", "/settings/groups"],
    ["Manage redirects", "/settings/redirects"],
    ["Edit Site settings", "/settings/site_settings"],
  ])("%s opens %s", async (name, path) => {
    answer("get", "/settings", all);
    const user = await openAdmin("/settings");
    await user.click(await screen.findByRole("button", { name }));
    await waitFor(() => expect(currentPath()).toBe(path));
  });

  it("lists the project's own settings apart from its own sections", async () => {
    answer("get", "/settings", all);
    await openAdmin("/settings");
    const table = within(await screen.findByRole("grid", { name: "Setting types" }));
    expect(table.getAllByRole("row")).toHaveLength(1 + 1);
    expect(table.getByRole("link", { name: "Site settings" })).toHaveAttribute("href", "/admin/settings/site_settings");
    expect(table.getByText("Name and logo.")).toBeInTheDocument();
  });

  it("leaves out what is switched off or not allowed", async () => {
    answer("get", "/settings", { ...all, show_sites: false, show_groups: false, show_audit: false, show_redirects: false, items: [] });
    await openAdmin("/settings");
    expect(await screen.findByText("No setting types registered")).toBeInTheDocument();
    for (const name of ["Manage sites", "Manage groups", "Manage redirects", "Open the audit log"])
      expect(screen.queryByRole("button", { name })).not.toBeInTheDocument();
  });
});
