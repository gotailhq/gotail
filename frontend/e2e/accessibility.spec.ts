// Every screen for people who see little or nothing, as far as a program can tell: names, headings, colours, sizes.
import type { Locator } from "@playwright/test";
import { barriers, expect, parts, test } from "./site";

for (const [device, width, theme] of [["a computer", 1280, "light"], ["a phone", 390, "dark"]] as const) {
  test(`every screen is open to all, on ${device} in the ${theme} theme`, async ({ page, cms }) => {
    test.slow();
    const image = await cms.image();
    const story = await cms.page({ title: "Fog", parts: parts({ type: "char", value: "Quay" }) }, "2");
    await cms.send("POST", `${story}/publish`, {});
    await cms.send("DELETE", await cms.page({ title: "Gone" }));
    const author = await cms.snippet("authors", { Name: "Ada" });
    const redirect = await cms.send("POST", "/redirects", { site: "1", old_path: "/old", url: "https://example.com" });
    const screens = ["", "/pages", "/pages/new", story, `${story}/revisions`, "/snippets", "/snippets/authors", "/snippets/authors/new", author, `${author}/revisions`];
    screens.push("/media", image, "/documents", "/users", "/users/new", "/users/1", "/settings", "/settings/options", "/settings/sites", "/settings/sites/new", "/settings/sites/1");
    screens.push("/settings/groups", "/settings/groups/new", "/settings/groups/editor", "/settings/redirects", "/settings/redirects/new", `/settings/redirects/${redirect.id}`);
    screens.push("/trash", "/audit", "/nowhere", "/pages/999");

    await page.addInitScript((theme) => localStorage.setItem("gotail.theme", theme), theme);
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width, height: 4000 }); // so that nothing is behind the bar at the bottom
    for (const path of screens) {
      await page.goto(`.${path}`);
      await expect(page.getByRole("heading").first()).toBeVisible();
      await expect(page.locator(".animate-pulse")).toHaveCount(0);
      expect.soft(await barriers(page), path).toEqual([]);
    }
  });
}

// 320 pixels are what is left of a usual window at a zoom of 400 %.
test("with a large zoom nothing lies beside the screen", async ({ page, cms }) => {
  const long = "A title that somebody has written without a thought for small screens";
  const story = await cms.page({ title: long, parts: parts({ type: "char", value: "Quay" }) }, "2");
  await page.setViewportSize({ width: 320, height: 640 });
  for (const path of ["", "/pages?section=2", story, `${story}/revisions`, "/media", "/users/1", "/settings/groups/editor", "/settings/redirects/new", "/trash", "/audit"]) {
    await page.goto(`.${path}`);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    await expect(page.locator(".animate-pulse")).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(320);
  }
  await page.goto(`.${story}`);
  const name = page.getByRole("button", { name: "Char", exact: true });
  expect(await name.evaluate((e) => e.scrollWidth > e.clientWidth)).toBe(false); // its buttons go below it
});

test("in high contrast mode one sees what is chosen, and where the keyboard is", async ({ page, cms }) => {
  await cms.image();
  await page.emulateMedia({ forcedColors: "active" });
  const colour = (of: Locator) => of.evaluate((e) => getComputedStyle(e).backgroundColor);
  await page.goto("./settings/groups/editor");
  const box = (name: string) => page.locator(".checkbox").filter({ hasText: name }).locator(".checkbox__control");
  expect(await colour(box("Create pages"))).not.toBe(await colour(box("Read the audit log")));
  const section = (name: string) => page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name });
  expect(await colour(section("Settings"))).not.toBe(await colour(section("Pages")));
  await page.keyboard.press("Tab");
  await page.keyboard.press("Tab");
  await expect(page.locator(":focus")).toHaveCSS("outline-style", "solid");
  await page.goto("./media");
  expect(await colour(page.getByRole("button", { name: "Grid" }))).not.toBe(await colour(page.getByRole("button", { name: "List" })));
});

test("whoever asks the system for more contrast gets stronger frames", async ({ page }) => {
  await page.goto("./settings/redirects/new");
  const field = page.getByRole("textbox", { name: /^Old path/ });
  // contrast compares the frame of the field with the white card around it, as WCAG does.
  const contrast = () =>
    field.evaluate((e) => {
      const canvas = new OffscreenCanvas(1, 1).getContext("2d")!;
      canvas.fillStyle = getComputedStyle(e).borderTopColor;
      canvas.fillRect(0, 0, 1, 1);
      const [r, g, b] = [...canvas.getImageData(0, 0, 1, 1).data].map((v) => (v / 255 <= 0.03928 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
      return 1.05 / (0.2126 * r + 0.7152 * g + 0.0722 * b + 0.05);
    });
  expect(await contrast()).toBeLessThan(2);
  await page.emulateMedia({ contrast: "more" });
  await expect.poll(contrast).toBeGreaterThan(3);
});
