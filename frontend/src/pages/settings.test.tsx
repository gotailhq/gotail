import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const types = [
  { table: "site_settings", display_name: "Site settings", description: "Name and logo.", icon: null, direct: false },
  { table: "shop", display_name: "Shop", icon: null, direct: true },
];
const cards = () => within(screen.getByRole("main")).getAllByRole("link").map((card) => card.textContent);

describe("the settings screen", () => {
  it("leads to the project's own settings, and to the admin's sections", async () => {
    answer("get", "/settings-types", { types });
    answer("get", "/settings", { sites: true, groups: true, redirects: true, audit: true });
    const user = await openAdmin("/settings");
    await screen.findByRole("link", { name: /^Audit log/ });
    expect(cards()).toHaveLength(5);
    expect(cards()[0]).toBe("Site settingsName and logo.");
    await user.click(screen.getByRole("link", { name: /^Sites/ }));
    await waitFor(() => expect(currentPath()).toBe("/settings/sites"));
  });

  it("leaves out what is switched off or not allowed", async () => {
    answer("get", "/settings-types", { types: [] });
    answer("get", "/settings", { sites: true, groups: true, redirects: false, audit: false });
    await openAdmin("/settings");
    await screen.findByRole("link", { name: /^Groups/ });
    expect(cards()).toHaveLength(2);
  });
});
