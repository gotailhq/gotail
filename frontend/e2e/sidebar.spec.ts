import type { Locator, Page } from "@playwright/test";
import { expect, SIGNED_OUT, test } from "./site";

const sidebar = (page: Page) => page.getByRole("complementary");
const account = (page: Page) => sidebar(page).getByRole("link", { name: /@/ });
const logOut = (page: Page) => sidebar(page).getByRole("button", { name: "Log out" });
const box = async (of: Locator) => (await of.boundingBox())!;

test("the account row sits at the bottom of the sidebar and opens the own profile", async ({ page }) => {
  await page.goto("./pages");
  await expect(account(page)).toHaveAccessibleName("Ada Admin admin@example.com");
  await expect(logOut(page)).toHaveCount(1);

  const [side, row, avatar, out] = await Promise.all([sidebar(page), account(page), account(page).getByText("AD", { exact: true }), logOut(page)].map(box));
  expect(row.x).toBeGreaterThanOrEqual(side.x);
  expect(row.x + row.width).toBeLessThanOrEqual(out.x);
  expect(out.x + out.width).toBeLessThanOrEqual(side.x + side.width);
  expect(side.y + side.height - (row.y + row.height)).toBeLessThanOrEqual(17);
  expect(Math.abs(avatar.y + avatar.height / 2 - (out.y + out.height / 2))).toBeLessThanOrEqual(2);
  expect(Math.min(out.width, out.height)).toBeGreaterThanOrEqual(28);

  const { user } = await (await page.request.get("api/me")).json();
  await account(page).click();
  await expect(page).toHaveURL(new RegExp(`/admin/users/${user.id}$`));
  await expect(page.getByLabel("Email")).toHaveValue("admin@example.com");
});

const LONG = "anastasia.svensson-worthington@a-rather-long-domain.example.com";

for (const [who, names, lines] of [
  ["with a name", { first_name: "Anastasia Wilhelmina", last_name: "Svensson-Worthington" }, ["Anastasia Wilhelmina Svensson-Worthington", LONG]],
  ["without a name", { first_name: "", last_name: "" }, [LONG, "Superuser"]],
] as const) {
  test(`a long address ${who} is cut off and does not widen the sidebar`, async ({ page }) => {
    await page.goto("./pages");
    const before = await box(sidebar(page));
    const lineHeight = (await box(account(page).getByText("admin@example.com"))).height;
    await page.route("**/admin/api/me", async (route) => {
      const response = await route.fetch();
      const me = await response.json();
      await route.fulfill({ response, json: { ...me, user: { ...me.user, ...names, email: LONG } } });
    });
    await page.reload();
    await expect(account(page)).toHaveAccessibleName(lines.join(" "));
    const address = account(page).getByText(LONG);
    await expect(address).toHaveCSS("text-overflow", "ellipsis");
    expect(await address.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    expect((await box(address)).height).toBeLessThan(lineHeight * 1.5);
    expect(await sidebar(page).evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    expect((await box(sidebar(page))).width).toBe(before.width);
    await expect(logOut(page)).toBeInViewport({ ratio: 1 });
  });
}

test.describe("logging out", () => {
  test.use({ storageState: SIGNED_OUT });

  test("ends the session, also for somebody who kept the cookie", async ({ page, site }) => {
    const { cookies } = await site.signIn("admin@example.com");
    await page.context().addCookies(cookies);
    await page.goto("./pages");
    const out = await box(logOut(page));
    await page.mouse.click(out.x + 2, out.y + out.height / 2);
    await expect(page).toHaveURL(/\/admin\/login$/);
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();

    await page.context().addCookies(cookies);
    expect((await page.request.get("api/me")).status()).toBe(401);
    await page.goto("./pages");
    await expect(page).toHaveURL(/\/admin\/login$/);
  });
});
