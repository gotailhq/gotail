import { expect, saveDraft, test, WIDE, type CMS } from "./site";
import type { Locator, Page } from "@playwright/test";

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
  expect([has("gallery").value, has("meta_title").value ?? "", has("no_index").checked]).toEqual([JSON.stringify([picture]), "Ferries", true]);
  expect(await cms.field(path, "headline")).toBe("Every half hour"); // as a draft of the original

  await page.getByRole("link", { name: "History" }).click();
  await expect(page.getByText("Copied from “The first ferry”")).toBeVisible();
  await page.goBack();
  await expect(titleOf(page)).toHaveValue("The night ferry");
  await expect(titleOf(page)).not.toBeFocused();
});

test("when the unsaved edits of a planned page are saved for its copy, the message says which of the two no longer goes live", async ({ page, cms }) => {
  const path = await cms.page({ title: "The first ferry", slug: "the-first-ferry" }, "2");
  await cms.send("POST", `${path}/schedule`, { at: "2095-01-03T08:00:00Z" });
  await page.goto(`.${path}`);
  await page.getByLabel("Headline").fill("Every half hour");
  await duplicate(page);
  await expect(titleOf(page)).toHaveValue("The first ferry (copy)");
  await expect(page.getByText(/^The original no longer goes live on .*2095/)).toBeVisible();
  await page.getByRole("button", { name: "Schedule again" }).click();
  await expect(page.getByText("Page scheduled")).toBeVisible();
  expect((await cms.send("GET", path)).page.schedule.at).toBe("2095-01-03T08:00:00Z");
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

// wrapped are the texts in some elements that take more than one line.
const wrapped = (of: Locator) =>
  of.evaluateAll((all) =>
    all.flatMap((el) => [...el.querySelectorAll("*")].filter((part) => part.children.length === 0 && part.textContent)).flatMap((part) => {
      const text = document.createRange();
      text.selectNodeContents(part);
      return new Set([...text.getClientRects()].map((r) => Math.round(r.top))).size > 1 ? [part.textContent] : [];
    }),
  );

for (const width of [390, 360, 320])
  test(`on a phone with ${width} pixels nothing wraps, neither in the menu of a page nor above the list`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 700 });
    const path = await published(cms, "Fog", "fog");
    await page.goto(`.${path}`);
    await page.getByLabel("Headline").fill("New");
    await openMenu(page);
    const item = (name: string) => page.getByRole("menuitem", { name });
    await expect(item("Duplicate")).toBeInViewport({ ratio: 1 });
    expect(await wrapped(page.getByRole("menuitem"))).toEqual([]);
    await item("Duplicate").click();
    await expect(titleOf(page)).toHaveValue("Fog (copy)");
    await expect(titleOf(page)).toBeInViewport({ ratio: 1 });

    await page.goto("./pages?section=2");
    for (const name of ["Select Fog", "Select Fog (copy)"]) await page.getByRole("checkbox", { name, exact: true }).check({ force: true });
    const bar = page.getByRole("region", { name: "Selected pages" });
    expect((await bar.boundingBox())!.height).toBeLessThan(60);
    await bar.getByRole("button", { name: "Actions: the selected pages" }).click();
    await expect(page.getByRole("menuitem")).toHaveText(["Publish", "Unpublish", "Move", "Duplicate", "Delete"]);
    await item("Duplicate").click();
    await expect(page.getByText("2 pages duplicated")).toBeVisible();
    await expect(rowsOf(page).filter({ hasNotText: "/" })).toHaveText(["Fog", "Fog (copy 2)", "Fog (copy)", "Fog (copy 3)"]);
  });
