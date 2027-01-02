import type { Page } from "@playwright/test";
import { expect, test } from "./site";

const boats = (page: Page) => page.getByRole("table", { name: "Boats" }).getByRole("rowheader");
const box = (page: Page) => page.getByRole("dialog", { name: "Filters" });
const control = (page: Page, name: string) => box(page).getByRole("group", { name });

test.beforeEach(async ({ cms }) => {
  const owner = (await cms.snippet("authors", { Name: "Ada" })).split("/").at(-1)!;
  await cms.snippet("boats", { Name: "Marie", Length: "40", Kind: "Ferry", Home: "Odesa", Owner: owner, Built: "2026-05-01", IsOut: "1" });
  await cms.snippet("boats", { Name: "Anne", Length: "12", Kind: "Tug", Home: "Hamburg", Built: "2026-06-30" });
  await cms.snippet("boats", { Name: "Oskar", Length: "25", Kind: "Ferry", Home: "Hull", Owner: owner });
});

test("filters narrow a list, and it is still like that after an entry and after a reload", async ({ page }) => {
  await page.goto("./snippets/boats");
  await expect(boats(page)).toHaveText(["Marie", "Anne", "Oskar"]);
  await page.getByRole("button", { name: "Filters" }).click();
  await control(page, "Kind").getByRole("button", { name: "Ferry" }).click();
  await expect(boats(page)).toHaveText(["Marie", "Oskar"]);
  await control(page, "Home port").getByRole("button").click();
  await page.getByRole("searchbox", { name: "Search in Home port" }).fill("h");
  await page.getByRole("option", { name: "Hull" }).click();
  await page.getByRole("option", { name: "Hamburg" }).click();
  await expect(boats(page)).toHaveText(["Oskar"]);
  await page.keyboard.press("Escape"); // clears the search,
  await page.keyboard.press("Escape"); // and closes the list, but not the box
  await expect(page.getByRole("listbox")).toHaveCount(0);
  await control(page, "Owner").getByRole("button").click();
  const chooser = page.getByRole("dialog", { name: "Choose from authors" });
  await chooser.getByRole("option", { name: "Ada" }).click();
  await chooser.getByRole("button", { name: "Select entry" }).click();
  await expect(chooser).toHaveCount(0);
  await expect(control(page, "Owner").getByRole("button").first()).toHaveText("Ada"); // the box is still open
  await page.keyboard.press("Escape");
  await expect(box(page)).toHaveCount(0);
  const inUse = [page.getByRole("button", { name: "Filters (3)" }), page.getByRole("button", { name: "Clear Kind: Ferry" })];
  for (const button of inUse) await expect(button).toBeVisible();

  await page.getByRole("link", { name: "Oskar", exact: true }).click();
  await page.getByRole("navigation", { name: "Breadcrumb" }).getByRole("link", { name: "Boats" }).click();
  for (const button of inUse) await expect(button).toBeVisible();
  await page.reload();
  await expect(boats(page)).toHaveText(["Oskar"]);
  for (const button of inUse) await expect(button).toBeVisible();
  await page.getByRole("button", { name: "Filters (3)" }).click();
  await box(page).getByRole("button", { name: "Clear all" }).click();
  await expect(boats(page)).toHaveCount(3);
});

test("filters by a day, a switch and a condition of the project", async ({ page }) => {
  await page.goto("./snippets/boats?built=2026-05-01..2026-05-01");
  await expect(boats(page)).toHaveText(["Marie"]);
  await page.getByRole("button", { name: "Clear Built: 1 May" }).click();
  await expect(boats(page)).toHaveCount(3);
  await page.getByRole("button", { name: "Filters" }).click();
  await box(page).getByRole("switch", { name: "Long" }).press("Space");
  await expect(boats(page)).toHaveText(["Marie", "Oskar"]);
  await control(page, "At sea").getByRole("button", { name: "No" }).click();
  await expect(boats(page)).toHaveText(["Oskar"]);
  await control(page, "Built").getByRole("button").click();
  await page.getByRole("button", { name: "Last 30 days" }).click();
  await expect(page.getByText("Nothing matches these filters.")).toBeVisible();
  expect(new URL(page.url()).search).toBe("?long=1&isout=no&built=30-days");
});

test("what is in use stays in one line, whatever the width", async ({ page }) => {
  await page.goto("./snippets/boats?kind=Ferry&kind=Tug&home=Hamburg&home=Odesa&owner=1&isout=no&long=1");
  const [search, more] = [page.getByRole("searchbox", { name: "Search boats" }), page.getByText(/^\+\d$/)];
  for (const width of [1280, 1000, 768]) {
    await page.setViewportSize({ width, height: 800 });
    await expect(page.getByRole("button", { name: "Filters (5)" })).toBeVisible();
    const shown = page.getByRole("button", { name: /^Clear / });
    await expect.poll(async () => (await shown.count()) + Number((await more.textContent())!.slice(1))).toBe(5);
    const line = (await search.boundingBox())!;
    for (const button of await shown.all()) {
      const at = (await button.boundingBox())!;
      expect(Math.abs(at.y + at.height / 2 - line.y - line.height / 2)).toBeLessThan(4);
    }
  }
});

test("on a phone there is one button, and its dialog says how many entries are left", async ({ page }) => {
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 700 });
    await page.goto("./snippets/boats?kind=Ferry");
    await expect(page.getByRole("button", { name: /^Clear/ })).toHaveCount(0);
    await page.getByRole("button", { name: "Filters (1)" }).click();
    await control(page, "Kind").getByRole("button", { name: "Tug" }).click();
    await expect(box(page).getByRole("button", { name: "Show 3 entries" })).toBeInViewport();
    await box(page).getByRole("switch", { name: "Long" }).press("Space");
    await box(page).getByRole("button", { name: "Show 2 entries" }).click();
    await expect(box(page)).toHaveCount(0);
    await expect(page.getByText("Marie")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
});

test("a filter says the year of other years", async ({ page }) => {
  await page.goto("./snippets/boats?built=2019-01-01..2019-12-31");
  await expect(page.getByRole("button", { name: "Clear Built: 1 Jan – 31 Dec 2019" })).toBeVisible();
});

test("on a phone, one filter can go and the others stay", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await page.goto("./snippets/boats?kind=Ferry&owner=1");
  await page.getByRole("button", { name: "Filters (2)" }).click();
  await expect(control(page, "Owner").getByRole("button", { name: "Ada" })).toBeVisible();
  const clear = control(page, "Owner").getByRole("button", { name: "Clear Owner" });
  await clear.click();
  await expect(clear).toHaveCount(0); // or there are two buttons for a moment, and Playwright gives up at once
  await expect(control(page, "Owner").getByRole("button")).toHaveText("Any");
  expect(new URL(page.url()).search).toBe("?kind=Ferry");
});

test("two quick choices both count on a slow computer", async ({ page }) => {
  await page.goto("./snippets/boats");
  await page.getByRole("button", { name: "Filters" }).click();
  const middle = async (name: string) => {
    const at = (await control(page, "Kind").getByRole("button", { name }).boundingBox())!;
    return [at.x + at.width / 2, at.y + at.height / 2] as const;
  };
  await expect(async () => expect(await middle("Ferry")).toEqual(await middle("Ferry"))).toPass(); // the box has come to rest
  const [ferry, tug] = [await middle("Ferry"), await middle("Tug")];
  await (await page.context().newCDPSession(page)).send("Emulation.setCPUThrottlingRate", { rate: 4 });
  await page.mouse.click(...ferry);
  await page.waitForTimeout(200);
  await page.mouse.click(...tug);
  await expect.poll(() => new URL(page.url()).search).toBe("?kind=Ferry&kind=Tug");
});

test("a filter that goes while somebody types a search stays away", async ({ page }) => {
  await page.goto("./snippets/boats?kind=Ferry&isout=no");
  await page.getByRole("searchbox", { name: "Search boats" }).fill("o");
  await page.getByRole("button", { name: "Clear At sea: No" }).click();
  await expect.poll(() => new URL(page.url()).search).toBe("?kind=Ferry&q=o");
});

test("a long choice stays in its column", async ({ page }) => {
  for (const width of [1280, 320]) {
    await page.setViewportSize({ width, height: 700 });
    await page.goto("./snippets/boats");
    await page.getByRole("button", { name: "Filters" }).click();
    const endOf = async (at: ReturnType<typeof control>) => at.boundingBox().then((b) => Math.round(b!.x + b!.width));
    await expect.poll(async () => (await endOf(control(page, "Kind"))) - (await endOf(control(page, "Kind").getByRole("button", { name: "Museum ship" })))).toBeGreaterThanOrEqual(0);
  }
});

test("a phone that lies on its side has the dialog as well", async ({ page }) => {
  await page.setViewportSize({ width: 667, height: 375 });
  await page.goto("./snippets/boats?kind=Ferry&isout=no");
  await expect(page.getByRole("button", { name: "Filters (2)" })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Clear/ })).toHaveCount(0);
  await page.getByRole("button", { name: "Filters (2)" }).click();
  await expect(box(page).getByRole("button", { name: "Clear all" })).toBeInViewport();
});
