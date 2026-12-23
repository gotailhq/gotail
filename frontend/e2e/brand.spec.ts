import { expect, test } from "./site";

test.use({ siteFlags: ["-brand"] });

test("a project's own name and logo take the place of GoTail's", async ({ page }) => {
  await page.goto("./pages");
  await expect(page).toHaveTitle("Pages · Harbour CMS");
  const home = page.getByRole("link", { name: "Dashboard" });
  await expect(home).toHaveText("Harbour CMSUI test");
  const picture = home.locator("img");
  await expect(picture).toHaveAttribute("src", "/favicon.ico");
  expect(await picture.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0);

  await page.context().clearCookies();
  await page.goto("./login");
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  await expect(page.getByText("Harbour CMS")).toBeVisible();
  await expect(page.locator("body")).not.toContainText("GoTail");
  await expect(page.locator("img:visible")).toHaveCount(1);
  await expect(page.locator("link[rel=icon]")).toHaveAttribute("href", "/favicon.ico");
});
