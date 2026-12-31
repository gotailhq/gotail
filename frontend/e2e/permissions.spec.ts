import type { BrowserContextOptions } from "@playwright/test";
import { CMS, expect, saveKey, test as base } from "./site";

const email = "media@example.com";
type Account = { id: number; session: BrowserContextOptions["storageState"] };

// page is signed in as an account whose group may only see the media.
const test = base.extend<{ account: Account }>({
  account: async ({ playwright, site, admin }, use) => {
    const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
    const cms = new CMS(request);
    await cms.send("POST", "/roles", { name: "media-only", permissions: ["admin:access", "media:view"] });
    const { id } = await cms.send("POST", "/users", { email, password: "secret123", role: "media-only", is_active: "1" });
    await request.dispose();
    await use({ id, session: await site.signIn(email) });
  },
  storageState: async ({ account }, use) => use(account.session),
});

const dashboard = { name: /^Dashboard/ };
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
  await page.getByRole("link", { name: "GoTail" }).click();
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
  await page.getByRole("link", { name: "Back to the dashboard" }).click();
  await expect(page.getByRole("heading", dashboard)).toBeVisible();

  await page.goBack();
  await page.getByRole("button", { name: "Your profile" }).click();
  await expect(page).toHaveURL(new RegExp(`/users/${account.id}$`));
  await expect(page.getByLabel("Email")).toHaveValue(email);
  await expect(page.getByText("Group", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Manage groups" })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Back", exact: true })).toHaveCount(0);
  await page.goBack();
  await expect(page.getByRole("link", { name: "Back to the dashboard" })).toBeVisible();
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
  await request.dispose();
});

test("when a group changes, the open admin of its accounts follows at the first refusal, and keeps what was typed", async ({ page, site, admin, playwright }) => {
  const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
  const cms = new CMS(request);
  const may = (...permissions: string[]) => cms.send("PUT", "/roles/media-only", { permissions: ["admin:access", ...permissions] });
  const sections = page.getByRole("navigation", { name: "Admin sections" }).getByRole("link");
  await page.goto("./media");
  await expect(sections).toHaveText(["Images", "Documents"]);
  await may("snippet:view", "snippet:edit");
  await sections.filter({ hasText: "Documents" }).click();
  await expect(page.getByText(refusal)).toBeVisible();
  await expect(sections).toHaveText(["Movies", "Snippets"]);

  await page.goto(`.${await cms.snippet("authors", { Name: "Ada" })}`);
  await page.getByLabel("Name").fill("Ada Lovelace");
  await may("media:view");
  await saveKey(page);
  await expect(page.getByRole("alert")).toContainText("permission denied");
  await expect(sections).toHaveText(["Images", "Documents"]);
  await expect(page.getByLabel("Name")).toHaveValue("Ada Lovelace");
  await request.dispose();
});

for (const [kind, view, edit, make, label] of [
  ["page", "page:view", "page:edit", (cms: CMS) => cms.page(), "Headline"],
  ["entry", "snippet:view", "snippet:edit", (cms: CMS) => cms.snippet("authors", { Name: "Ada" }), "Name"],
] as const) {
  test(`the form of a ${kind} with unsaved edits stays open when the right to edit it is gone, and is saved once that is back`, async ({ page, site, admin, playwright }) => {
    const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
    const cms = new CMS(request);
    const may = (...permissions: string[]) => cms.send("PUT", "/roles/media-only", { permissions: ["admin:access", ...permissions] });
    await may(view, edit);
    const path = await make(cms);
    await page.goto(`.${path}`);
    const field = page.getByLabel(label);
    await field.fill("Typed words");
    await may(view);
    await saveKey(page);
    await expect(page.getByRole("alert")).toContainText("permission denied");
    await page.waitForTimeout(300); // for the answer to who one is
    await expect(field).toBeEditable();

    await page.route("**/admin/api/me", (route) => route.fulfill({ status: 500, json: { error: "The database is away." } }));
    await saveKey(page);
    await page.waitForTimeout(300);
    await expect(field).toHaveValue("Typed words");
    await page.unroute("**/admin/api/me");

    await may(view, edit);
    await saveKey(page);
    await expect(page.getByText(/^(Draft|Entry) saved$/)).toBeVisible();
    await expect(field).toBeEditable();
    expect(await cms.field(path, label === "Name" ? "Name" : "headline")).toBe("Typed words");

    // With nothing typed the form closes with the next refusal.
    await may(view);
    await page.reload();
    await expect(field).not.toBeEditable();
    await request.dispose();
  });
}

test("a section that the group may not open says so also after an edited form", async ({ page, site, admin, playwright }) => {
  const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
  const cms = new CMS(request);
  await cms.send("PUT", "/roles/media-only", { permissions: ["admin:access", "snippet:view", "snippet:edit"] });
  const path = await cms.snippet("authors", { Name: "Ada" });
  await page.goto("./users");
  await expect(page.getByText(refusal)).toBeVisible();
  await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Snippets" }).click();
  await page.getByRole("link", { name: /Authors/ }).first().click();
  await page.getByRole("link", { name: "Ada", exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await page.getByLabel("Name").fill("Ada Lovelace");
  await page.evaluate(() => history.go(-3));
  await page.getByRole("button", { name: "Discard changes" }).click();
  await expect(page).toHaveURL(/users$/);
  await expect(page.getByText(refusal)).toBeVisible();
  await request.dispose();
});

const viewer = base.extend<{ looking: BrowserContextOptions["storageState"] }>({
  looking: async ({ playwright, site, admin }, use) => {
    const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
    const cms = new CMS(request);
    await cms.send("POST", "/users", { email: "viewer@example.com", password: "secret123", role: "viewer", is_active: "1" });
    await cms.send("POST", "/redirects", { site: "1", old_path: "/old", url: "https://example.com" });
    await cms.snippet("authors", { Name: "Seen" });
    await request.dispose();
    await use(await site.signIn("viewer@example.com"));
  },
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

viewer("the Viewer group selects no pages in the list, because there is nothing to do with them", async ({ page }) => {
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto("./pages");
    await expect(page.getByRole("link", { name: "Home", exact: true })).toBeVisible();
    await expect(page.getByRole("checkbox")).toHaveCount(0);
  }
});

viewer("a link in a text that may only be read leads to its page, in a tab of its own", async ({ page, playwright, site, admin }) => {
  const request = await playwright.request.newContext({ baseURL: `${site.url}/admin/`, storageState: admin });
  const path = await new CMS(request).page({ body: `<p>To <a href="page:2">the harbour</a> and <a href="page:99999">the ferry</a></p>` });
  await request.dispose();
  await page.goto(`.${path}`);
  const opened = page.waitForEvent("popup");
  await page.getByText("the harbour").click();
  expect((await opened).url()).toBe(`${site.url}/`);
  await page.getByText("the ferry").click();
  await expect(page.getByText("This page was deleted.")).toBeVisible();
  expect(page.url()).toContain(path);
});

viewer("a form that may only be seen cannot be changed", async ({ page }) => {
  await page.goto("./snippets/authors/1");
  await expect(page.getByLabel("Name")).toBeDisabled();
  await expect(page.getByLabel("Name")).toHaveValue("Seen");
  await page.goto("./pages/2");
  await expect(page.getByRole("textbox", { name: /^Title/ })).toBeDisabled();
});
