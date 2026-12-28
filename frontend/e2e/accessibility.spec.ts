// Every screen for people who see little or nothing, as far as a program can tell: names, headings, colours, sizes.
import type { Locator } from "@playwright/test";
import { barriers, expect, parts, saveDraft, SIGNED_OUT, test } from "./site";

for (const [device, width, theme] of [["a computer", 1280, "light"], ["a phone", 390, "dark"]] as const) {
  test(`every screen is open to all, on ${device} in the ${theme} theme`, async ({ page, cms }) => {
    test.slow();
    const image = await cms.image();
    const story = await cms.page({ title: "Fog", parts: parts({ type: "char", value: "Quay" }) }, "2");
    await cms.send("POST", `${story}/publish`, {});
    await cms.send("DELETE", await cms.page({ title: "Gone" }));
    const author = await cms.snippet("authors", { Name: "Ada" });
    const redirect = await cms.send("POST", "/redirects", { site: "1", old_path: "/old", url: "https://example.com" });
    const screens = ["", "/pages", "/pages?section=2", "/pages/new", story, `${story}/revisions`, "/snippets", "/snippets/authors", "/snippets/authors/new", author, `${author}/revisions`];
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
  const name = page.getByRole("button", { name: "Short text", exact: true });
  expect(await name.evaluate((e) => e.scrollWidth > e.clientWidth)).toBe(false); // its buttons are in a menu
});

test("on a phone the bar below a page is one line, and what has no room there is behind one button", async ({ browser, site, cms, baseURL }) => {
  const path = await cms.page({}, "2");
  await cms.send("POST", `${path}/publish`, {});
  const { fields } = await cms.send("GET", path);
  await cms.send("PUT", path, { ...Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""])), headline: "New" });
  await cms.send("POST", "/roles", { name: "publishers", display_name: "Publishers", permissions: ["admin:access", "page:view", "page:publish", "page:unpublish"] });
  // An editor has "Submit for review" there. Who may publish but not edit has more buttons than there is room for.
  for (const role of ["editor", "publishers"]) await cms.send("POST", "/users", { email: `${role}@bar.example`, password: "secret123", first_name: "Ines", role, is_active: "1" });
  for (const email of ["editor@bar.example", "publishers@bar.example", "admin@example.com"]) {
    const page = await (await browser.newContext({ storageState: await site.signIn(email), baseURL, viewport: { width: 390, height: 800 }, hasTouch: true, isMobile: true })).newPage();
    await page.goto(`.${path}`);
    const [more, history] = [page.getByRole("button", { name: "More", exact: true }), page.getByRole("link", { name: "History" })];
    await expect(more).toBeVisible();
    await expect(history).toBeHidden();
    for (const width of [1024, 720, 640, 460, 430, 418, 390, 372, 360, 320]) {
      await page.setViewportSize({ width, height: 800 });
      await expect.poll(() => page.locator(".action-bar").evaluate((e) => e.clientHeight), `${email} at ${width}`).toBeLessThan(65);
    }
    await more.tap();
    await expect(email.startsWith("publishers") ? page.getByRole("button", { name: "Publish later" }) : page.getByRole("link", { name: "View page" })).toBeFocused();
    await expect(history).toBeVisible();
    await page.locator(".animate-in").first().waitFor({ state: "detached" });
    expect(await barriers(page, "target-size")).toEqual([]);
    await page.keyboard.press("Escape");
    await expect(history).toBeHidden();
    await expect(more).toBeFocused();
    await more.press("Enter");
    await expect(history).toBeVisible();
    for (let i = 0; i < 2; i++) await page.keyboard.press("Shift+Tab"); // to its button, and on
    await expect(history).toBeHidden();
    await more.tap();
    await page.getByRole("heading", { level: 1 }).tap();
    await expect(history).toBeHidden();
  }
  const page = await (await browser.newContext({ storageState: await site.signIn("admin@example.com"), baseURL, viewport: { width: 320, height: 800 }, hasTouch: true, isMobile: true })).newPage();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "More", exact: true }).tap();
  await page.getByRole("button", { name: "Delete" }).tap();
  await page.getByRole("alertdialog").getByRole("button", { name: "Cancel" }).tap();
  await expect(page.getByRole("button", { name: "More", exact: true })).toBeFocused();
});

test("the first letter moves nothing, and on a phone the state of a page is one line above its title", async ({ browser, admin, cms, baseURL }) => {
  const path = await cms.page({ headline: "Fog" }, "2");
  await cms.send("POST", `${path}/publish`, {});
  const { fields } = await cms.send("GET", path);
  await cms.send("PUT", path, { ...Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""])), headline: "Rain" });
  for (const width of [640, 390, 360, 320]) {
    const page = await (await browser.newContext({ storageState: admin, baseURL, viewport: { width, height: 800 }, hasTouch: true, isMobile: true })).newPage();
    await page.goto(`.${path}`);
    const [title, state, form] = [page.getByRole("heading", { level: 1 }), page.getByRole("button", { name: "Unpublished changes" }), page.getByRole("tab", { name: "Content" })];
    const top = async (at: typeof title) => (await at.boundingBox())!.y;
    await expect(state).toBeVisible();
    if (width < 640) expect(await top(state)).toBeLessThan(await top(title));
    const before = await top(form);
    await page.getByRole("textbox", { name: /^Title/ }).first().pressSequentially("!");
    await expect(page.getByText(width > 376 ? "Unsaved edits" : "Unsaved", { exact: true })).toBeVisible();
    await page.evaluate(() => scrollTo(0, 0));
    expect(await top(form), `at ${width}`).toBe(before);
  }
});

// 1280 x 1024 at 400 %. A browser on a small notebook leaves even less.
test.describe("in a low window", () => {
  test.use({ viewport: { width: 320, height: 256 } });

  test("there is room for the work between what stays in place", async ({ page, cms }) => {
    await cms.image();
    const story = await cms.page({}, "2");
    await page.goto(".");
    await page.getByRole("button", { name: "Open navigation" }).click();
    await expect(page.getByRole("link", { name: "Images" })).toBeInViewport({ ratio: 1 });

    await page.goto(`.${story}`);
    await page.getByRole("textbox", { name: /^Notes/ }).click();
    await expect(page.getByRole("banner")).not.toBeInViewport();
    expect(await page.locator(".action-bar").evaluate((e) => e.clientHeight)).toBeLessThan(60);

    await page.getByRole("button", { name: /^Choose image/ }).click();
    await page.getByRole("option", { name: "quay.png" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Select image" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);

    await page.getByRole("button", { name: "Publishing actions" }).click();
    const items = page.getByRole("menuitem");
    await expect(items.first()).toBeVisible();
    expect(await items.evaluateAll((all) => all.filter((e) => e.scrollHeight > e.clientHeight).length)).toBe(0); // no text lies on the next one

    await page.goto("./audit");
    await page.getByRole("button", { name: "Any dates" }).click();
    await page.getByRole("button", { name: "Today", exact: true }).hover();
    await page.mouse.wheel(0, 1000);
    await expect(page.getByRole("gridcell").last()).toBeInViewport();
  });

  test("a dialog shows why it has refused", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await page.getByRole("textbox", { name: /^Headline/ }).fill("New");
    await page.context().clearCookies();
    await page.keyboard.press("Control+s");
    await page.getByRole("textbox", { name: "Password" }).fill("not this one");
    await page.keyboard.press("Enter");
    const why = page.getByRole("dialog").getByRole("alert");
    await expect(why).toBeInViewport({ ratio: 1 });
    const { x, y } = (await why.boundingBox())!;
    expect(await why.evaluate((e, [x, y]) => e.contains(document.elementFromPoint(x, y)), [x + 5, y + 5])).toBe(true); // the buttons are not above it
  });

  test("an address that is typed opens at its top", async ({ page, cms }) => {
    await page.goto(`.${await cms.page()}`);
    await page.getByRole("textbox", { name: /^Notes/ }).click();
    expect(await page.evaluate(() => scrollY)).toBeGreaterThan(200);
    await page.goto("./users/1");
    await expect(page.getByRole("heading", { level: 1 })).toBeInViewport();
  });
});

test("a message does not lie on a question that has no room beside it", async ({ page, cms }) => {
  await page.setViewportSize({ width: 700, height: 500 });
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("textbox", { name: /^Headline/ }).fill("New");
  await saveDraft(page);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /Publish later/ }).click();
  await expect(page.getByRole("dialog", { name: "Publish later" })).toBeVisible();
  const levels = await page.evaluate(() => [".toast-region", ".modal__backdrop"].map((name) => Number(getComputedStyle(document.querySelector(name)!).zIndex)));
  expect(levels[0]).toBeLessThan(levels[1]);
});

test("with larger letters a number keeps both of its buttons, and a list has room for its words", async ({ page, cms }) => {
  const story = await cms.page({ title: "Fog" }, "2");
  const larger = () => page.addStyleTag({ content: "html { font-size: 200% }" }); // as the setting of a browser does
  await page.goto(`.${story}`);
  await larger();
  const group = page.locator(".number-field__group").first();
  const edges = await group.evaluate((e) => [e, e.querySelector("[slot=increment]")!].map((x) => x.getBoundingClientRect().right));
  expect(edges[1]).toBeLessThanOrEqual(edges[0]);
  await page.goto("./pages?section=2");
  await expect(page.getByRole("link", { name: "Fog", exact: true })).toBeVisible();
  await larger();
  await expect(page.getByRole("columnheader", { name: "Address" })).toBeHidden(); // each row is an item, with the label beside the value
});

test("what is new in a comparison, and what is wrong with a field, shows without colours", async ({ page, cms, browser, baseURL }) => {
  const story = await cms.page({ headline: "Fog" });
  await cms.send("POST", `${story}/publish`, {});
  await page.goto(`.${story}`);
  await page.getByRole("textbox", { name: /^Headline/ }).fill("Rain");
  await saveDraft(page);
  await page.getByRole("button", { name: /Unpublished changes/ }).click();
  await expect(page.locator("ins")).toHaveCSS("text-decoration-line", "underline");
  await expect(page.locator("del")).toHaveCSS("text-decoration-line", "line-through");

  const outside = await (await browser.newContext({ storageState: SIGNED_OUT, baseURL })).newPage();
  await outside.addInitScript(() => localStorage.setItem("gotail.theme", "dark"));
  await outside.goto("./login");
  await outside.getByRole("textbox", { name: "Email" }).fill("ada");
  await outside.getByRole("button", { name: "Sign in" }).click();
  await expect(outside.getByRole("textbox", { name: "Email" })).toHaveAccessibleDescription(/@/); // in the words of the browser
  await expect(outside.locator(".field-error")).toHaveCount(2);
  expect(await barriers(outside)).toEqual([]);
  await outside.context().close();
});

test("a hand that is not steady ticks a row beside its box, and reaches the name of an icon", async ({ page, cms }) => {
  await cms.page({}, "2");
  await page.goto("./pages?section=2");
  const box = page.getByRole("checkbox", { name: /^Select Page/ });
  const { x, y } = (await page.locator("tbody .checkbox__control").boundingBox())!;
  await page.mouse.click(x - 8, y - 8);
  await expect(box).toBeChecked();

  await page.getByRole("button", { name: "Collapse the sidebar" }).click();
  await page.getByRole("link", { name: "Images" }).hover();
  const name = page.getByRole("tooltip");
  await expect(name).toBeVisible();
  await name.hover();
  await page.waitForTimeout(400); // longer than it stays by itself
  await expect(name).toBeVisible();
  await page.mouse.move(700, 700);
  await expect(name).toBeHidden();
});

test("nothing moves for whoever asks the system for less motion", async ({ page, cms }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto(`.${await cms.page()}`);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await expect(page.locator(".dropdown__popover")).toHaveCSS("animation-duration", "0.001s");
  await expect(page.locator(".gotail-menu-chevron").first()).toHaveCSS("transition-property", "none");
});

test("a dialog that a finger has opened gives the keyboard back, also where nothing moves", async ({ browser, cms, storageState, baseURL }) => {
  const context = await browser.newContext({ storageState, baseURL, hasTouch: true, reducedMotion: "reduce" });
  const page = await context.newPage();
  await page.goto(`.${await cms.page()}`);
  const more = page.getByRole("button", { name: "Publishing actions" });
  await more.tap();
  await page.getByRole("menuitem", { name: "Publish later" }).tap();
  await expect(page.getByRole("dialog", { name: "Publish later" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(more).toBeFocused();
  await context.close();
});

test("in high contrast mode one sees what is chosen, and where the keyboard is", async ({ page, cms }) => {
  await cms.image();
  const story = await cms.page();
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
  await page.goto(`.${story}`);
  await page.getByRole("tab", { name: "Content" }).press("Tab"); // the tabs around all fields know that the keyboard is in them
  await expect(page.getByRole("textbox", { name: /^Title/ })).toBeFocused();
  await expect(page.locator(":focus")).toHaveCSS("outline-style", "solid");
  await expect(page.locator(".tabs").first()).toHaveCSS("outline-style", "none");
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
  await page.goto("./users/1");
  await expect(page.getByRole("radio", { name: "Light" })).not.toHaveCSS("box-shadow", "none"); // chosen, and not only blue
});
