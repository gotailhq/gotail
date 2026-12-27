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
    answer("get", "/settings", { version: "0.1.0", sites: true, groups: true, redirects: true, audit: true });
    const user = await openAdmin("/settings");
    await screen.findByRole("link", { name: /^Audit log/ });
    expect(screen.getByText("GoTail 0.1.0")).toBeInTheDocument();
    expect(cards()).toHaveLength(5);
    expect(cards()[0]).toBe("Site settingsName and logo.");
    await user.click(screen.getByRole("link", { name: /^Sites/ }));
    await waitFor(() => expect(currentPath()).toBe("/settings/sites"));
  });

  it("leaves out what is switched off or not allowed", async () => {
    answer("get", "/settings-types", { types: [] });
    answer("get", "/settings", { version: "", sites: true, groups: true, redirects: false, audit: false });
    await openAdmin("/settings");
    await screen.findByRole("link", { name: /^Groups/ });
    expect(screen.queryByText(/^GoTail /)).not.toBeInTheDocument();
    expect(cards()).toHaveLength(2);
  });
});

it("a path of the site can be saved in a URL block, though a browser takes it for no address", async () => {
  const link = { type: "url", label: "Link", kind: "url" };
  answer("get", "/settings-types", { types });
  answer("get", "/settings/shop", { type_name: "Shop", fields: [{ name: "links", label: "Links", kind: "stream", allowed_blocks: [link], value: '{"items":[{"type":"url","value":""}]}' }] });
  const saved = answer("put", "/settings/shop", {});
  const user = await openAdmin("/settings/shop");
  await user.type(await screen.findByRole("textbox", { name: "Link" }), "/contact");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(saved).toHaveLength(1));
  expect(saved[0].body.links).toContain('"/contact"');
});
