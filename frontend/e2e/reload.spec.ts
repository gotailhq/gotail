import { editor, expect, holdAnswers, test, waitForScreens } from "./site";

test("a reload shows the screen from before until the new one is complete", async ({ page }) => {
  await page.goto("./users");
  await expect(page.getByRole("link", { name: "admin@example.com" }).first()).toBeVisible();
  const go = await holdAnswers(page);
  await page.reload();
  const picture = page.locator("#picture");
  await expect(picture.locator("tbody")).toContainText("admin@example.com");
  await expect(picture).toHaveJSProperty("inert", true);
  await expect(page).toHaveTitle(/^Users · /);
  await expect(page.locator("#root")).toBeEmpty();
  go();
  await expect(picture).toHaveCount(0);
  await expect(page.locator("#root tbody")).toContainText("admin@example.com");
});

test.describe("with a preview", () => {
  test.use({ siteFlags: ["-templates"], viewport: { width: 1600, height: 900 } });

  test("it does not slide in again", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await page.getByRole("button", { name: "Preview", exact: true }).click();
    await expect(page.locator('iframe[title^="Preview of"]')).toBeVisible();
    await holdAnswers(page);
    await page.reload();
    await expect(page.locator("#picture aside[aria-label=Preview]")).toHaveCSS("transition-property", "none");
  });
});

test("the keyboard finds its next place after a reload as well", async ({ page, cms }) => {
  await cms.image();
  await page.goto(`.${await cms.page()}`);
  await expect(editor(page)).toBeVisible();
  await page.reload();
  await expect(page.locator("#root").getByRole("textbox", { name: "Body" })).toBeVisible();
  await expect(page.locator("#picture")).toHaveCount(0);
  const cover = page.getByRole("group", { name: /^Cover/ });
  await cover.getByRole("button", { name: "Choose image" }).press("Enter");
  await page.getByRole("dialog").getByRole("option").first().press("Enter");
  await page.getByRole("button", { name: "Select image" }).press("Enter");
  await cover.getByRole("button", { name: "Clear selection" }).press("Enter");
  await expect(cover.getByRole("button", { name: "Choose image" })).toBeFocused();
});

test("a typed password is not kept for a reload", async ({ page }) => {
  await page.goto("./users/new");
  await page.getByRole("textbox", { name: /^Email/ }).fill("new@example.com");
  await page.getByLabel(/^Password/).fill("a-secret-word");
  await holdAnswers(page);
  page.on("dialog", (dialog) => void dialog.accept());
  await page.reload();
  const html = await page.locator("#picture").innerHTML();
  expect(html).toContain("new@example.com");
  expect(html).not.toContain("a-secret-word");
});

test("nothing of the admin is kept after signing out", async ({ page, context }) => {
  await page.goto("./users");
  await expect(page.locator("#root tbody")).toContainText("admin@example.com");
  await context.clearCookies(); // as when it has expired
  await page.reload();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(page.locator("#picture")).toHaveCount(0);
  await page.reload();
  expect(await page.evaluate(() => sessionStorage.getItem("gotail.picture"))).toBeNull();
});

test("a screen that is opened for the first time appears in one piece", async ({ page, cms }) => {
  const path = await cms.page();
  await waitForScreens(page);
  await page.goto("./");
  await expect(page.getByRole("heading", { name: /^Dashboard/ })).toBeVisible();
  const gaps = await page.evaluateHandle(() => {
    const seen: string[] = [];
    const look = () => document.querySelectorAll("#root .animate-pulse").forEach((el) => seen.push(el.className));
    new MutationObserver(look).observe(document.body, { childList: true, subtree: true });
    return seen;
  });
  await page.evaluate((to) => (window as any).gotailAdmin.navigate(to), path);
  await expect(editor(page)).toHaveText("Text");
  await expect(page.getByRole("textbox", { name: "Rating" })).toHaveValue("3");
  await page.getByRole("link", { name: "Users" }).click();
  await expect(page.getByRole("heading", { name: "Users" })).toBeVisible();
  expect(await gaps.jsonValue()).toEqual([]);
});
