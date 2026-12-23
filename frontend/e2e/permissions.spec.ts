import type { BrowserContextOptions } from "@playwright/test";
import { CMS, expect, test as base } from "./site";

const email = "media@example.com";
type Account = { id: number; session: BrowserContextOptions["storageState"] };

// page is signed in as an account whose group may only see the media.
const test = base.extend<object, { account: Account }>({
  account: [
    async ({ playwright, site, admin }, use) => {
      const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
      const cms = new CMS(request);
      await cms.send("POST", "/roles", { name: "media-only", permissions: ["admin:access", "media:view"] });
      const { id } = await cms.send("POST", "/users", { email, password: "secret123", role: "media-only", is_active: "1" });
      await request.dispose();
      await use({ id, session: await site.signIn(email) });
    },
    { scope: "worker" },
  ],
  storageState: async ({ account }, use) => use(account.session),
});

const dashboard = { name: "Dashboard", exact: true };
const refusal = "You do not have access to this section";

test("the sidebar offers only what the group may open", async ({ page, cms }) => {
  expect((await cms.send("GET", "/me")).user.permissions).toEqual(["admin:access", "media:view"]);

  await page.goto("./");
  const sections = page.getByRole("navigation", { name: "Admin sections" }).getByRole("link");
  for (const name of ["Images", "Documents"]) {
    await sections.filter({ hasText: name }).click();
    await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
    await expect(page.getByText(`No ${name.toLowerCase()} yet`)).toBeVisible();
  }
  await expect(sections).toHaveText(["Images", "Documents"]);
  await page.getByRole("link", dashboard).click();
  await expect(page.getByRole("heading", dashboard)).toBeVisible();
});

for (const path of ["pages", "pages/1", "snippets", "users", "settings", "settings/groups", "audit"]) {
  test(`/${path} says that the group has no access`, async ({ page }) => {
    await page.goto(`./${path}`);
    await expect(page.getByText(refusal)).toBeVisible();
    await expect(page.getByRole("table")).toHaveCount(0);
  });
}

test("a refused section leads back to the dashboard and to the own profile, which has no choice of group", async ({ page, account }) => {
  await page.goto("./settings");
  await page.getByRole("button", { name: "Back to the dashboard" }).click();
  await expect(page.getByRole("heading", dashboard)).toBeVisible();

  await page.goBack();
  await page.getByRole("button", { name: "Your profile" }).click();
  await expect(page).toHaveURL(new RegExp(`/users/${account.id}$`));
  await expect(page.getByLabel("Email")).toHaveValue(email);
  await expect(page.getByText("Group", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Manage groups" })).toHaveCount(0);
  await page.getByRole("button", { name: "Back" }).click();
  await expect(page.getByRole("heading", dashboard)).toBeVisible();
});

test("somebody who may publish but not edit gets only the publishing buttons", async ({ page, site, admin, playwright }) => {
  const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
  const path = await new CMS(request).page();
  await new CMS(request).send("PUT", "/roles/media-only", { name: "media-only", permissions: ["admin:access", "media:view", "page:view", "page:publish"] });
  await page.goto(`.${path}`);
  await expect(page.getByRole("button", { name: /^(Save|Delete)/ })).toHaveCount(0);
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await expect(page.getByText("Page published")).toBeVisible();
  await expect(page.getByRole("button", { name: "Publish changes" })).toBeDisabled();
  await new CMS(request).send("PUT", "/roles/media-only", { name: "media-only", permissions: ["admin:access", "media:view"] });
  await request.dispose();
});

const viewer = base.extend<object, { looking: BrowserContextOptions["storageState"] }>({
  looking: [
    async ({ playwright, site, admin }, use) => {
      const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
      const cms = new CMS(request);
      await cms.send("POST", "/users", { email: "viewer@example.com", password: "secret123", role: "viewer", is_active: "1" });
      await cms.send("POST", "/redirects", { site: "1", old_path: "/old", url: "https://example.com" });
      await cms.snippet("authors", { Name: "Seen" });
      await request.dispose();
      await use(await site.signIn("viewer@example.com"));
    },
    { scope: "worker" },
  ],
  storageState: async ({ looking }, use) => use(looking),
});

viewer("the Viewer group is offered nothing that it may not do", async ({ page }) => {
  for (const [path, seen] of [
    ["pages", "Home"],
    ["pages/2", "Home"],
    ["snippets", "Authors"],
    ["snippets/authors", "Seen"],
    ["snippets/authors/1", "Your group can see this"],
    ["media", "No images yet"],
    ["documents", "No documents yet"],
    ["users", "admin@example.com"],
    ["users/1", "Your group can see this"],
    ["settings", "Options"],
    ["settings/options", "Your group can see this"],
    ["settings/sites", "localhost"],
    ["settings/sites/1", "Your group can see this"],
    ["settings/groups", "Moderator"],
    ["settings/groups/editor", "Your group can see this"],
    ["settings/redirects", "/old"],
    ["settings/redirects/1", "Your group can see this"],
  ]) {
    await page.goto(`./${path}`);
    await expect(page.getByText(seen).first(), path).toBeVisible();
    await expect(page.getByRole("button", { name: /^(Add|New|Create|Save|Upload|Delete)/, disabled: false }), path).toHaveCount(0);
  }
});

viewer("a form that may only be seen cannot be changed", async ({ page }) => {
  await page.goto("./snippets/authors/1");
  await expect(page.getByLabel("Name")).toBeDisabled();
  await expect(page.getByLabel("Name")).toHaveValue("Seen");
  await page.goto("./pages/2");
  await expect(page.getByRole("textbox", { name: /^Title/ })).toBeDisabled();
});
