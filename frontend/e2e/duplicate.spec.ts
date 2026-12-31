import { expect, saveDraft, test, WIDE, type CMS } from "./site";
import type { Page } from "@playwright/test";

const titleOf = (page: Page) => page.getByRole("textbox", { name: /^Title/ });
const idOf = (path: string) => path.split("/").pop()!;
const rowsOf = (page: Page) => page.getByRole("table", { name: "Pages" }).getByRole("rowheader").getByRole("link");

const openMenu = async (page: Page) => page.getByRole("button", { name: "Publishing actions" }).click();
const duplicate = async (page: Page) => {
  await openMenu(page);
  await page.getByRole("menuitem", { name: "Duplicate" }).click();
  await expect(page.getByText("Page duplicated")).toBeVisible();
};

async function published(cms: CMS, title: string, slug: string, values = {}) {
  const path = await cms.page({ title, slug, ...values }, "2");
  await cms.send("POST", `${path}/publish`);
  return path;
}

test("a copy opens with its title marked, and gets an address of its own", async ({ page, cms }) => {
  const picture = idOf(await cms.image("quay.png", WIDE));
  const path = await published(cms, "The first ferry", "the-first-ferry", { headline: "Every hour", gallery: JSON.stringify([picture]), meta_title: "Ferries", no_index: "1" });
  await page.goto(`.${path}`);
  await page.getByLabel("Headline").fill("Every half hour"); // not saved yet
  await duplicate(page);
  await expect(page).not.toHaveURL(new RegExp(`${path}$`));
  const copied = new URL(page.url()).pathname.replace("/admin", "");
  await expect(titleOf(page)).toHaveValue("The first ferry (copy)");
  await expect(titleOf(page)).toBeFocused();
  await expect(page.locator("main").getByText("/the-first-ferry-copy")).toBeVisible();
  await expect(page.getByRole("heading", { level: 1 })).toBeInViewport();
  await page.keyboard.type("The night ferry"); // in place of what is marked
  await expect(titleOf(page)).toHaveValue("The night ferry");
  await expect(page.getByLabel("Headline")).toHaveValue("Every half hour");
  await saveDraft(page);
  await expect(page.locator("main").getByText("/the-night-ferry")).toBeVisible();
  const { page: row, fields } = await cms.send("GET", copied);
  const has = (name: string) => fields.find((f: { name: string }) => f.name === name);
  expect(row).toMatchObject({ title: "The night ferry", live: false, url: "/the-night-ferry" });
  expect([has("gallery").value, has("meta_title").value ?? "", has("no_index").checked]).toEqual([JSON.stringify([picture]), "", true]);
  expect(await cms.field(path, "headline")).toBe("Every half hour"); // as a draft of the original

  await page.getByRole("link", { name: "History" }).click();
  await expect(page.getByText("Copied from “The first ferry”")).toBeVisible();
  await page.goBack();
  await expect(titleOf(page)).toHaveValue("The night ferry");
  await expect(titleOf(page)).not.toBeFocused();
});

test("several pages are duplicated in the list, each right behind its original", async ({ page, cms }) => {
  for (const [title, slug] of [["The first ferry", "the-first-ferry"], ["Fog", "fog"], ["The new bridge", "the-new-bridge"]]) await published(cms, title, slug);
  await page.goto("./pages?section=2");
  await expect(rowsOf(page).filter({ hasNotText: "/" })).toHaveText(["The first ferry", "Fog", "The new bridge"]);
  await page.getByRole("checkbox", { name: "Select The first ferry" }).check({ force: true });
  await page.getByRole("checkbox", { name: "Select The new bridge" }).check({ force: true });
  await page.getByRole("button", { name: "Duplicate" }).click();
  await expect(page.getByText("2 pages duplicated")).toBeVisible();
  await expect(rowsOf(page).filter({ hasNotText: "/" })).toHaveText(["The first ferry", "The first ferry (copy)", "Fog", "The new bridge", "The new bridge (copy)"]);
  await expect(page.getByRole("row", { name: /The new bridge \(copy\)/ })).toContainText("Draft");
  await expect(page.getByText(" selected")).toHaveCount(0);
});
