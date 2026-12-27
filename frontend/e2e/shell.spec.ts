import { expect, holdAnswers, test } from "./site";

test("the sidebar marks one entry", async ({ page, cms }) => {
  const marked = page.getByRole("navigation", { name: "Admin sections" }).locator("[aria-current=page]");
  for (const [path, entry] of [
    [await cms.snippet("movies", { Name: "Marked" }), "Movies"],
    ["/snippets/authors", "Snippets"],
  ]) {
    await page.goto(`.${path}`);
    await expect(marked).toHaveText([entry]);
  }
});

test("the global search opens what is shown", async ({ page, cms }) => {
  await cms.snippet("movies", { Name: "Alphaville" });
  const beta = await cms.snippet("movies", { Name: "Betamax" });
  await page.goto("./");
  await page.getByRole("button", { name: /^Search/ }).click();
  const dialog = page.getByRole("dialog", { name: "Search" });
  const box = dialog.getByRole("searchbox");
  await box.fill("alphaville");
  await expect(dialog.getByRole("option", { name: "Alphaville" })).toBeVisible();
  const go = await holdAnswers(page);
  await box.fill("betamax");
  await page.keyboard.press("Enter"); // there is no result yet
  go();
  await expect(dialog.getByRole("option", { name: "Betamax" })).toBeVisible();
  await expect(page).toHaveURL(/\/admin\/?$/);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`${beta}$`));
});

test("the account is asked for once, and does not wait for the scripts", async ({ page }) => {
  const asked: string[] = [];
  page.on("request", (request) => request.url().endsWith("/api/me") && asked.push(request.url()));
  const account = page.waitForResponse("**/api/me");
  await page.route("**/index.js", async (route) => {
    await account;
    await route.continue();
  });
  await page.goto("./");
  await expect(page.getByRole("heading", { name: /^Dashboard/ })).toBeVisible();
  expect(asked).toHaveLength(1);
});
