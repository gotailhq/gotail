import { devices } from "@playwright/test";
import { expect, PNG, test } from "./site";

const focused = "document.activeElement?.getAttribute('aria-label') ?? document.activeElement?.textContent";

test("Tab reaches everything in the rows of a list, and Enter opens a page", async ({ page, cms }) => {
  const path = await cms.page();
  const title = await cms.field(path, "title");
  await page.goto("./pages");
  await page.getByRole("searchbox").fill(title);
  await expect(page.getByRole("row")).toHaveCount(2);
  const seen: string[] = [];
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press("Tab");
    seen.push(String(await page.evaluate(focused)).trim());
  }
  expect(seen).toEqual(["Select all pages of this list", `Select ${title}`, title]);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${path}$`));
});

test("Ctrl+K opens the search from inside a list, and the arrows keep the chosen result in view", async ({ page, cms }) => {
  for (let i = 0; i < 12; i++) await cms.page({ headline: "Lighthouse" });
  await page.goto("./pages");
  await page.getByRole("checkbox", { name: "Select all pages of this list" }).focus();
  await page.keyboard.press("Control+k");
  const dialog = page.getByRole("dialog", { name: "Search" });
  await dialog.getByRole("searchbox").fill("Page");
  await expect(dialog.getByRole("option").nth(9)).toBeVisible();
  for (let i = 0; i < 9; i++) await page.keyboard.press("ArrowDown");
  const chosen = dialog.getByRole("option", { selected: true });
  await expect(chosen).toBeInViewport({ ratio: 1 });
  // A screen reader hears of it, although the keyboard stays in the search box.
  await expect(dialog.getByRole("searchbox")).toBeFocused();
  await expect(dialog.getByRole("searchbox")).toHaveAttribute("aria-activedescendant", (await chosen.getAttribute("id"))!);
  await expect(dialog.getByRole("status")).toHaveText("12 results");
});

test("Ctrl+S saves the alt text that is being typed in the list of images", async ({ page, cms }) => {
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles({ name: "crane.png", mimeType: "image/png", buffer: PNG });
  await expect(page.getByText("1 image uploaded")).toBeVisible();
  await page.getByRole("button", { name: "List" }).click();
  await page.getByRole("textbox", { name: /alt text/i }).first().fill("A crane");
  await page.keyboard.press("Control+s");
  await expect(page.getByText("Alt text saved")).toBeVisible();
  expect((await cms.send("GET", "/media")).images[0].alt_text).toBe("A crane");
});

test("a long title does not make the screen wider than the window", async ({ page, cms }) => {
  const path = await cms.page();
  const { fields } = await cms.send("GET", path);
  const values = Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""]));
  await cms.send("PUT", path, { ...values, title: "Summer timetable of the ferries between the islands and the mainland, with every stop and every price of the season" });
  for (const width of [390, 768, 1024]) {
    await page.setViewportSize({ width, height: 800 });
    for (const screen of [path, `${path}/revisions`]) {
      await page.goto(`.${screen}`);
      await expect(page.getByRole("navigation", { name: "Breadcrumbs" })).toBeVisible();
      expect(await page.evaluate("document.documentElement.scrollWidth - document.documentElement.clientWidth"), `${screen} at ${width}`).toBeLessThanOrEqual(0);
    }
  }
});

test("without a mouse the buttons of an image can be seen", async ({ browser, admin, baseURL, cms, page }) => {
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles({ name: "quay.png", mimeType: "image/png", buffer: PNG });
  await expect(page.getByText("1 image uploaded")).toBeVisible();
  const { defaultBrowserType: _, ...tablet } = devices["iPad Pro 11 landscape"];
  const touch = await (await browser.newContext({ ...tablet, storageState: admin, baseURL })).newPage();
  await touch.goto("./media");
  const edit = touch.getByRole("button", { name: "Edit quay" });
  await expect(edit.locator("xpath=ancestor::span[contains(@class,'transition-opacity')]")).toHaveCSS("opacity", "1");
});

test("the keyboard focus on the button for a file in a chooser can be seen", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("button", { name: "Choose image" }).click();
  const input = page.getByRole("dialog").locator("input[type=file]");
  for (let i = 0; i < 5 && !(await input.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press("Tab");
  await expect(input).toBeFocused();
  await expect(input.locator("xpath=ancestor::*[contains(@class,'border-dashed')]")).toHaveCSS("outline-style", "solid");
});
