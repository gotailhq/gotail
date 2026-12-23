import type { Locator, Page } from "@playwright/test";
import { expect, SIGNED_OUT, test } from "./site";

const sidebar = (page: Page) => page.getByRole("complementary");
const account = (page: Page) => sidebar(page).getByRole("link", { name: /@/ });
const box = async (of: Locator) => (await of.boundingBox())!;

test("the account card sits at the bottom of the sidebar and opens the own profile", async ({ page }) => {
  await page.goto("./pages");
  await expect(account(page)).toHaveAccessibleName("Ada Admin admin@example.com");
  await expect(account(page).getByText("AA", { exact: true })).toBeVisible();
  const [side, card] = [await box(sidebar(page)), await box(account(page))];
  expect(side.y + side.height - (card.y + card.height)).toBeLessThanOrEqual(17);

  const { user } = await (await page.request.get("api/me")).json();
  await account(page).click();
  await expect(page).toHaveURL(new RegExp(`/admin/users/${user.id}$`));
  await expect(page.getByLabel("Email")).toHaveValue("admin@example.com");
  await expect(page.getByRole("button", { name: "Log out" })).toBeVisible();
});

const LONG = "anastasia.svensson-worthington@a-rather-long-domain.example.com";

for (const [who, names, second] of [
  ["with a name", { first_name: "Anastasia Wilhelmina", last_name: "Svensson-Worthington" }, "Anastasia Wilhelmina Svensson-Worthington"],
  ["without a name", { first_name: "", last_name: "" }, "Superuser"],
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
    await expect(account(page).getByText(second)).toBeVisible();
    const address = account(page).getByText(LONG);
    await expect(address).toHaveCSS("text-overflow", "ellipsis");
    expect(await address.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    expect((await box(address)).height).toBeLessThan(lineHeight * 1.5);
    expect(await account(page).evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    expect((await box(sidebar(page))).width).toBe(before.width);
    await expect(account(page)).toBeInViewport({ ratio: 1 });
  });
}

test("a profile that cannot be loaded still lets its owner log out", async ({ page }) => {
  await page.goto("./pages");
  await page.route("**/admin/api/users/*", (route) => route.fulfill({ status: 500, json: { error: "Broken." } }));
  await account(page).click();
  await expect(page.getByText("Broken.")).toBeVisible();
  await expect(page.getByRole("button", { name: "Log out" })).toBeEnabled();
});

test.describe("logging out", () => {
  test.use({ storageState: SIGNED_OUT });

  test("ends the session, also for somebody who kept the cookie", async ({ page, site }) => {
    const { cookies } = await site.signIn("admin@example.com");
    await page.context().addCookies(cookies);
    await page.goto("./pages");
    await account(page).click();
    await page.getByRole("button", { name: "Log out" }).click();
    await expect(page).toHaveURL(/\/admin\/login$/);
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();

    await page.context().addCookies(cookies);
    expect((await page.request.get("api/me")).status()).toBe(401);
    await page.goto("./pages");
    await expect(page).toHaveURL(/\/admin\/login$/);
  });
});

test("the sidebar collapses to icons, and stays that way", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 420 });
  await page.goto("./pages");
  const width = () => page.locator("#admin-sidebar").evaluate((bar) => bar.getBoundingClientRect().width);
  const card = page.getByRole("link", { name: /admin@example.com/ });
  await expect(card).toBeInViewport({ ratio: 1 });
  await page.getByRole("button", { name: "Collapse the sidebar" }).click();
  await expect.poll(width).toBe(64);
  await page.reload();
  await expect(page.locator("#picture")).toHaveCount(0);
  expect(await width()).toBe(64);
  await expect(card).toBeInViewport({ ratio: 1 });
  const images = page.getByRole("link", { name: "Images" });
  await page.mouse.move(600, 200); // a pointer that comes from somewhere
  await images.hover();
  await expect(page.getByRole("tooltip")).toHaveText("Images");
  await images.click();
  await expect(page.getByRole("heading", { name: "Images" })).toBeVisible();

  await page.setViewportSize({ width: 390, height: 700 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expect(page.getByRole("link", { name: "Documents" })).toHaveText("Documents");
  await expect.poll(width).toBe(256);
  await page.getByRole("button", { name: "Close navigation" }).click();
  await page.setViewportSize({ width: 1280, height: 420 });
  await page.getByRole("button", { name: "Expand the sidebar" }).click();
  await expect.poll(width).toBe(256);
});

test("the profile chooses between light and dark, and the choice stays", async ({ page }) => {
  const root = page.locator("html");
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("./users/1");
  await expect(root).toHaveAttribute("data-theme", "light");
  await page.getByRole("radio", { name: "Dark" }).click();
  await expect(root).toHaveAttribute("data-theme", "dark");
  await page.reload();
  await expect(page.getByRole("radio", { name: "Dark" })).toBeChecked();
  await expect(root).toHaveAttribute("data-theme", "dark");
  await page.getByRole("radio", { name: "Like the system" }).click();
  await expect(root).toHaveAttribute("data-theme", "dark");
  await page.emulateMedia({ colorScheme: "light" });
  await expect(root).toHaveAttribute("data-theme", "light");
});
