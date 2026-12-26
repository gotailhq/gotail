import type { Page } from "@playwright/test";
import { expect, saveDraft, test, type CMS } from "./site";

const headline = (page: Page) => page.getByRole("textbox", { name: "Headline" });
const question = (page: Page) => page.getByRole("alertdialog", { name: "Discard the draft?" });

async function live(cms: CMS) {
  const path = await cms.page({ headline: "Online" }, "2");
  await cms.send("POST", `${path}/publish`);
  return path;
}

async function askToDiscard(page: Page) {
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: "Discard draft" }).click();
  await expect(question(page)).toBeVisible();
}

test("a draft is discarded, and comes back from the history", async ({ page, cms }) => {
  const path = await live(cms);
  await page.goto(`.${path}`);
  await headline(page).fill("Draft");
  await saveDraft(page);
  await askToDiscard(page);
  await question(page).getByRole("button", { name: "Discard draft" }).click();
  await expect(page.getByText("Draft discarded")).toBeVisible();
  await expect(headline(page)).toHaveValue("Online");
  await expect(page.getByRole("button", { name: "Unpublished changes" })).toHaveCount(0);
  expect((await cms.send("GET", path)).page.has_unpublished_changes).toBeUndefined();

  await page.getByRole("button", { name: "History" }).click();
  const versions = page.getByRole("table", { name: "Versions" }).locator("tbody tr");
  await expect(versions.first()).toContainText("Draft discarded");
  await expect(versions.first()).toContainText("Current");
  await expect(versions.first()).toContainText("Published");
  await versions.nth(1).getByRole("button", { name: "Restore" }).click();
  await page.getByRole("button", { name: "Restore this version" }).click();
  await expect(headline(page)).toHaveValue("Draft");
  await expect(page.getByRole("button", { name: "Unpublished changes" })).toBeVisible();
});

test("a draft that somebody else has changed is looked at before it is discarded", async ({ page, cms }) => {
  const path = await live(cms);
  await cms.send("PUT", path, { title: "Shared", slug: "shared", headline: "Mine", body: "<p>Text</p>", rating: "3", price: "1" });
  await page.clock.install();
  await page.goto(`.${path}`);
  await expect(headline(page)).toHaveValue("Mine");
  await askToDiscard(page);
  await cms.send("PUT", path, { title: "Shared", slug: "shared", headline: "Theirs", body: "<p>Text</p>", rating: "3", price: "1" });
  await question(page).getByRole("button", { name: "Discard draft" }).click();
  const refusal = "This has changed since you opened it. Please look at it again.";
  await expect(question(page)).toContainText(refusal);
  await question(page).getByRole("button", { name: "Cancel" }).click();
  await expect(headline(page)).toHaveValue("Theirs");

  await askToDiscard(page);
  await cms.send("PUT", path, { title: "Shared", slug: "shared", headline: "Theirs again", body: "<p>Text</p>", rating: "3", price: "1" });
  await page.mouse.move(200, 200);
  await page.clock.fastForward(21_000); // the editor asks for news, and shows them below the question
  await expect(page.getByRole("textbox", { name: "Headline", includeHidden: true })).toHaveValue("Theirs again");
  await question(page).getByRole("button", { name: "Discard draft" }).click();
  await expect(question(page)).toContainText(refusal);
  expect(await cms.field(path, "headline")).toBe("Theirs again");
  await question(page).getByRole("button", { name: "Cancel" }).click();
  await askToDiscard(page);
  await question(page).getByRole("button", { name: "Discard draft" }).click();
  await expect(headline(page)).toHaveValue("Online");
});

test("the buttons of an editor fit on a narrow phone", async ({ cms, browser, site, baseURL }) => {
  const path = await live(cms);
  await cms.send("PUT", path, { title: "Shared", slug: "shared", headline: "New", body: "<p>Text</p>", rating: "3", price: "1" });
  await cms.send("POST", "/users", { email: "yann@discard.example", password: "secret123", role: "editor", is_active: "1" });
  const page = await (await browser.newContext({ storageState: await site.signIn("yann@discard.example"), baseURL, viewport: { width: 320, height: 800 }, hasTouch: true, isMobile: true })).newPage();
  await page.goto(`.${path}`);
  await expect(page.getByRole("button", { name: "Submit for review" })).toBeVisible();
  const { x, width } = (await page.getByRole("button", { name: "Back", exact: true }).boundingBox())!;
  expect(x + width).toBeLessThanOrEqual(320);
});

test.describe("beside the preview", () => {
  test.use({ siteFlags: ["-templates"] });

  test("the preview goes back to the published version as well", async ({ page, cms }) => {
    const path = await live(cms);
    await page.goto(`.${path}`);
    await page.getByRole("button", { name: "Preview" }).click();
    const shown = page.frameLocator('iframe[title^="Preview of"]').getByRole("heading", { level: 2 });
    await headline(page).fill("Draft");
    await saveDraft(page);
    await expect(shown).toHaveText("Draft");
    await askToDiscard(page);
    await question(page).getByRole("button", { name: "Discard draft" }).click();
    await expect(shown).toHaveText("Online");
  });
});
