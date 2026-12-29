import type { Locator, Page } from "@playwright/test";
import { expect, saveKey, test, WIDE } from "./site";

const marker = (page: Page) => page.getByRole("slider", { name: "Focal point" });
const unsaved = (page: Page) => page.getByText("Unsaved edits", { exact: true });

// spot is where a part of the picture is on the screen.
async function spot(page: Page, across: number, down: number) {
  const { x, y, width, height } = await marker(page).evaluate((el) => el.parentElement!.getBoundingClientRect().toJSON());
  return [x + width * across, y + height * down] as const;
}

// isNear allows for a finger or a mouse, which have whole pixels.
const isNear = (page: Page, across: number, down: number) =>
  expect.poll(async () => {
    const [x, y] = (await marker(page).getAttribute("aria-valuetext"))!.match(/\d+/g)!.map(Number);
    return Math.max(Math.abs(x - across), Math.abs(y - down));
  }).toBeLessThan(2);

// crops are the samples: what they show of the picture, in percent.
const crops = (page: Page) => page.locator("figure img").evaluateAll((all) => all.map((img) => getComputedStyle(img).objectPosition));

test("a click says what the crops of an image keep in view", async ({ page, cms }) => {
  const path = await cms.image("crane.png", WIDE);
  await page.goto(`.${path}`);
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "50% from the left, 50% from the top");
  await expect(page.getByRole("button", { name: "Use the middle" })).toHaveCount(0);
  expect(await crops(page)).toEqual(["50% 50%", "50% 50%", "50% 50%"]);

  await page.mouse.click(...(await spot(page, 0.75, 0.2)));
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "75% from the left, 20% from the top");
  expect(await crops(page)).toEqual(["50% 0%", "100% 50%", "90% 50%"]);
  await expect(unsaved(page)).toBeVisible();
  await saveKey(page);
  await expect(page.getByText("Image saved")).toBeVisible();
  expect(await cms.field(path, "focal_point")).toBe("300,40");
  await page.reload();
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "75% from the left, 20% from the top");

  await page.goto("./media");
  const small = (within: Locator) => expect(within.locator('img[src*="crane"]')).toHaveCSS("object-position", "75% 20%");
  await small(page.getByRole("list", { name: "Images" }));
  await page.getByRole("button", { name: "List", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "Alt text for crane" })).toBeVisible();
  await small(page.getByRole("main"));
  await page.goto(`.${await cms.page({ cover: path.split("/")[2] })}`);
  await small(page.getByRole("main"));
  await page.getByRole("button", { name: "Change image" }).click();
  await small(page.getByRole("dialog"));

  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Use the middle" }).click();
  await saveKey(page);
  await expect(page.getByText("Image saved")).toBeVisible();
  expect(await cms.field(path, "focal_point")).toBe("");
});

test("a click beside the resting marker counts, and one with another button does not", async ({ page, cms }) => {
  await page.goto(`.${await cms.image("crane.png", WIDE)}`);
  await expect(marker(page)).toBeVisible();
  const [x, y] = await spot(page, 0.5, 0.5);
  const [oneX] = await spot(page, 0.51, 0.5);
  const percent = oneX - x;
  await page.mouse.click(x + 4 * percent, y); // on the marker
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "54% from the left, 50% from the top");
  await page.mouse.move(x + 2 * percent, y); // a hand is never quite still
  await page.mouse.down();
  await page.mouse.move(x + 2 * percent + 2, y + 1);
  await page.mouse.up();
  await isNear(page, 52, 50);
  await page.mouse.down({ button: "right" });
  await page.mouse.move(x + 20 * percent, y);
  await page.mouse.up({ button: "right" });
  await isNear(page, 52, 50);
});

test("the marker can be dragged, and moved with the arrow keys", async ({ page, cms }) => {
  await page.setViewportSize({ width: 1280, height: 500 }); // so low that the arrow keys could scroll
  await page.goto(`.${await cms.image("crane.png", WIDE)}`);
  await expect(marker(page)).toBeVisible();
  const [x, y] = await spot(page, 0.5, 0.5);
  await page.mouse.move(x + 8, y - 6); // taken beside its middle
  await page.mouse.down();
  await page.mouse.move(...(await spot(page, 0.7, 0.5)), { steps: 3 });
  const [toX, toY] = await spot(page, 0.25, 0.75);
  await page.mouse.move(toX + 8, toY - 6);
  await page.mouse.up();
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "25% from the left, 75% from the top");
  await page.mouse.move(x, y); // nobody holds it any more
  await marker(page).press("ArrowRight");
  await marker(page).press("ArrowRight");
  await marker(page).press("Shift+ArrowUp");
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "27% from the left, 65% from the top");
  for (let i = 0; i < 4; i++) await marker(page).press("Shift+ArrowLeft");
  await expect(marker(page)).toHaveAttribute("aria-valuetext", "0% from the left, 65% from the top");
  const scrolled = await page.evaluate(() => scrollY);
  for (let i = 0; i < 3; i++) await marker(page).press("ArrowDown");
  await page.waitForTimeout(200); // browsers scroll smoothly
  expect(await page.evaluate(() => scrollY)).toBe(scrolled);

  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Use the middle" })).toBeFocused();
  await page.keyboard.press("Enter"); // and the button is gone
  await expect(marker(page)).toBeFocused();
});

test("two people at the same image keep what the other one has changed", async ({ page, cms }) => {
  const path = await cms.image("crane.png", WIDE);
  await page.goto(`.${path}`);
  await expect(marker(page)).toBeVisible();
  await cms.send("PUT", path, { focal_point: "300,40" }); // somebody else
  await page.getByRole("textbox", { name: "Alt text" }).fill("A crane");
  await saveKey(page);
  await expect(page.getByText("Image saved")).toBeVisible();
  expect([await cms.field(path, "alt_text"), await cms.field(path, "focal_point")]).toEqual(["A crane", "300,40"]);

  await page.reload();
  await expect(page.locator("#picture")).toHaveCount(0); // of the screen before
  await expect(marker(page)).toBeVisible();
  await cms.send("PUT", path, { alt_text: "A crane at dawn" });
  await marker(page).press("ArrowRight");
  await saveKey(page);
  await expect(page.getByText("Image saved")).toBeVisible();
  expect([await cms.field(path, "alt_text"), await cms.field(path, "focal_point")]).toEqual(["A crane at dawn", "304,40"]);
});

test("on a phone a finger taps on the picture, drags the marker, and scrolls over both", async ({ browser, admin, baseURL, cms }) => {
  const path = await cms.image("crane.png", WIDE);
  const page = await (await browser.newContext({ storageState: admin, baseURL, viewport: { width: 390, height: 700 }, hasTouch: true, isMobile: true })).newPage();
  await page.goto(`.${path}`);
  await expect(marker(page)).toBeVisible();
  const finger = await page.context().newCDPSession(page);
  const swipe = async (from: readonly [number, number], dx: number, dy: number) => {
    const touch = (type: "touchStart" | "touchMove" | "touchEnd", points: { x: number; y: number }[]) => finger.send("Input.dispatchTouchEvent", { type, touchPoints: points });
    await touch("touchStart", [{ x: from[0], y: from[1] }]);
    for (let i = 1; i <= 8; i++) await touch("touchMove", [{ x: from[0] + (dx * i) / 8, y: from[1] + (dy * i) / 8 }]);
    await touch("touchEnd", []);
  };
  const scrolled = () => page.evaluate(() => Math.round(scrollY));

  const before = await spot(page, 0, 0);
  await page.touchscreen.tap(...(await spot(page, 0.75, 0.5)));
  await isNear(page, 75, 50);
  await expect(unsaved(page)).toBeVisible();
  expect(await spot(page, 0, 0)).toEqual(before); // the picture stays where it is

  const [[x, y], [toX, toY]] = [await spot(page, 0.75, 0.5), await spot(page, 0.25, 0.25)];
  await swipe([x, y], toX - x, toY - y);
  await isNear(page, 25, 25);
  expect(await scrolled()).toBe(0);

  await swipe(await spot(page, 0.75, 0.8), 0, -150);
  await expect.poll(scrolled).toBeGreaterThan(50);
  await isNear(page, 25, 25);
});

test("a long file name does not make the screen wider than a phone", async ({ page, cms }) => {
  await page.goto(`.${await cms.image("the-ferry-comes-in-early-on-a-cold-morning-in-november.png", WIDE)}`);
  await expect(marker(page)).toBeVisible();
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 700 });
    const wider = () => page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    await expect.poll(wider, `${width}`).toBeLessThanOrEqual(0);
  }
});

test("an account that may only look sees the point, and cannot move it", async ({ browser, site, cms, baseURL }) => {
  const [without, path] = [await cms.image("quay.png", WIDE), await cms.image("crane.png", WIDE)];
  await cms.send("PUT", path, { focal_point: "300,40" });
  await cms.send("POST", "/roles", { name: "readers", permissions: ["admin:access", "media:view"] });
  await cms.send("POST", "/users", { email: "rae@example.com", password: "secret123", first_name: "Rae", role: "readers", is_active: "1" });
  const page = await (await browser.newContext({ storageState: await site.signIn("rae@example.com"), baseURL })).newPage();
  await page.goto(`.${path}`);
  await expect(page.locator("figure img").first()).toHaveCSS("object-position", "50% 0%");
  await expect(page.getByText("It stays in view wherever the picture is cropped.", { exact: true })).toBeVisible();
  await page.getByRole("main").locator("img").first().click();
  await expect(marker(page)).toHaveCount(0);
  await expect(unsaved(page)).toBeHidden();
  await page.goto(`.${without}`);
  await expect(page.getByRole("heading", { name: "Preview" })).toBeVisible();
  await expect(page.getByText("Focal point")).toHaveCount(0);
});

const LOGO = Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 90 30"><path fill="#0160e0" d="M0 0h90v30z"/></svg>');

test("an SVG is shown whole, and can be chosen where it is welcome", async ({ page, cms }) => {
  const [logo] = [await cms.image("logo.svg", LOGO), await cms.image("crane.png", WIDE)];
  const whole = async (within: Locator) => {
    const picture = within.locator('img[src$="/logo.svg"]');
    await expect(picture).toHaveCSS("object-fit", "contain");
    await expect(picture).toHaveCSS("background-image", /^linear-gradient/); // the grid behind it
  };
  await page.goto(`.${logo}`);
  await whole(page.getByRole("main"));
  await expect(page.getByText("90×30")).toBeVisible();
  await expect(marker(page)).toHaveCount(0);
  await page.getByRole("textbox", { name: "Alt text" }).fill("A blue flag");
  await saveKey(page);
  await expect(page.getByText("Image saved")).toBeVisible();

  await page.goto("./media");
  await whole(page.getByRole("list", { name: "Images" }));

  // A text takes it, and a field only when its project has asked for SVGs.
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("button", { name: "Image", exact: true }).first().click();
  const dialog = page.getByRole("dialog");
  await whole(dialog);
  await dialog.getByRole("option", { name: /logo/ }).dblclick();
  await expect(page.getByRole("textbox", { name: "Body" }).locator('img[src$="/logo.svg"]')).toHaveCSS("width", "90px"); // as on the site
  await page.getByRole("button", { name: "Choose image" }).click();
  await expect(dialog.getByRole("option")).toHaveCount(1);
  await expect(dialog.getByRole("option", { name: /crane/ })).toBeVisible();
  await dialog.getByLabel("choose a file").setInputFiles({ name: "logo.svg", mimeType: "image/svg+xml", buffer: LOGO });
  await expect(dialog.getByText("logo.svg is not one of the types this field accepts (PNG, JPEG, GIF or WebP).")).toBeVisible();
});
