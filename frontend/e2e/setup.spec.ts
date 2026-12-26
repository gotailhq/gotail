import type { Page } from "@playwright/test";
import { expect, SIGNED_OUT, test } from "./site";

test.use({ siteFlags: ["-empty"], storageState: SIGNED_OUT });

const account = { email: "ada@example.com", password: "secret123" };
const create = (page: Page) => page.getByRole("button", { name: "Create account" });

async function fillIn(page: Page) {
  await page.getByLabel("First name").fill("Ada");
  await page.getByLabel("Last name").fill("Admin");
  await page.getByLabel("Email").fill(account.email);
  await page.getByRole("textbox", { name: "Password" }).fill(account.password);
}

test("without a link the screen says where to find it, and fills the window", async ({ page }) => {
  await page.goto("./setup");
  await expect(page.getByText("the server prints a one-time setup URL to its terminal output")).toBeVisible();
  await expect(page.getByRole("textbox")).toHaveCount(0);
  const screen = await page.locator("#root > *").first().boundingBox();
  expect(screen!.width).toBe(page.viewportSize()!.width); // without a strip for a scrollbar that is not there
});

test("the sign-in screen leads to the first account, and a link that was used leads back to it", async ({ page, request }) => {
  await page.goto("./login");
  await expect(page.getByText("There is no account yet.")).toBeVisible();
  await page.route("**/admin/api/setup", (route) => route.fulfill({ json: { open: false } }));
  await page.goto("./setup?token=used");
  await expect(page.getByText("There is an account already")).toBeVisible();
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByLabel("Email")).toBeVisible();
  await expect(page.getByText("There is no account yet.")).toHaveCount(0);
  expect(await (await request.get("api/setup")).json()).toEqual({ open: true });
});

test("a wrong link makes no account and keeps what was typed", async ({ page, request }) => {
  await page.goto("./setup?token=wrong");
  await fillIn(page);
  await create(page).click();
  await expect(page.getByText("This setup link no longer works.")).toBeVisible();
  await expect(create(page)).toBeEnabled();
  await expect(page.getByLabel("Email")).toHaveValue(account.email);
  expect((await request.post("api/login", { data: account })).status()).toBe(401);
});

test("a good link sends the account once it is complete, and the sign-in screen opens", async ({ page }) => {
  const sent: unknown[] = [];
  await page.route("**/admin/api/setup", (route) => {
    if (route.request().method() === "GET") return route.continue();
    sent.push(route.request().postDataJSON());
    return route.fulfill({ status: 204 });
  });
  await page.goto("./setup?token=tok-123");
  await create(page).click();
  await expect(page.getByLabel("Email")).toBeFocused();
  await fillIn(page);
  await create(page).click();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(sent).toEqual([{ token: "tok-123", ...account, first_name: "Ada", last_name: "Admin" }]);
});
