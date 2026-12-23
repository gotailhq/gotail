import type { Page } from "@playwright/test";
import { expect, holdSaves, parts, PNG, saveDraft, saveKey, test, type CMS } from "./site";

const title = (page: Page) => page.getByRole("textbox", { name: /^Title/ });
const number = (page: Page, name: string) => page.getByRole("textbox", { name });
const unsaved = (page: Page) => page.getByText("Unsaved edits", { exact: true });
const save = (page: Page) => page.getByRole("button", { name: "Save", exact: true });
const blocks = async (cms: CMS, path: string) => JSON.parse(await cms.field(path, "parts")).items;

test("text typed while a save is running is kept", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  const headline = page.getByLabel("Headline");
  await headline.fill("New");
  await saveKey(page);
  await held;
  await headline.fill("Newer");
  release();
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(headline).toHaveValue("Newer");
  await expect(unsaved(page)).toBeVisible();
  expect(await cms.field(path, "headline")).toBe("New");
});

test("a saved form never shows the old text again", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const headline = page.getByLabel("Headline");
  await headline.fill("New");
  await title(page).fill("Renamed");
  await page.route(`**/admin/api${path}`, async (route) => {
    if (route.request().method() === "GET") await expect(page.getByText("Draft saved")).toBeVisible();
    await route.fallback();
  });
  const seen = await page.evaluateHandle(() => {
    const values = new Set<string | undefined>();
    const look = () => {
      values.add(document.querySelector<HTMLInputElement>("[name=headline]")?.value);
      requestAnimationFrame(look);
    };
    look();
    return values;
  });
  await saveKey(page);
  await expect(page.getByRole("heading", { name: "Renamed" })).toBeVisible();
  await expect(headline).toHaveValue("New");
  expect(await seen.evaluate((values) => [...values])).toEqual(["New"]);
});

test("a setting can be saved twice", async ({ page, cms }) => {
  await page.goto("./settings/options");
  const motto = page.getByLabel("Motto");
  for (const text of ["Second", "Third"]) {
    await motto.fill(text);
    await saveKey(page);
    await expect(unsaved(page)).toBeHidden();
    await expect(save(page)).toBeEnabled();
    await expect(motto).toHaveValue(text);
    expect(await cms.field("/settings/options", "Motto")).toBe(text);
  }
  await expect(page).toHaveTitle(/^Options · /);
});

test("every kind of record can be changed", async ({ page, cms, request }) => {
  const upload = async (kind: string, file: { name: string; mimeType: string; buffer: Buffer }) => (await request.post(`api/${kind}/upload`, { multipart: { file } })).json();
  const { image } = await upload("media", { name: "dot.png", mimeType: "image/png", buffer: PNG });
  const { document } = await upload("documents", { name: "dot.txt", mimeType: "text/plain", buffer: Buffer.from("dot") });
  const { id: account } = await cms.send("POST", "/users", { email: "changed@example.com", password: "secret123" });
  const { id: redirect } = await cms.send("POST", "/redirects", { site: "1", old_path: "/gone", url: "https://example.com" });
  for (const [path, label, text] of [
    ["/settings/options", "Motto", "Changed"],
    ["/settings/sites/1", "Site name", "Changed"],
    ["/settings/groups/viewer", "Name", "Changed"],
    [`/settings/redirects/${redirect}`, "…or to an address", "https://example.com/changed"],
    [`/users/${account}`, "First name", "Changed"],
    [`/media/${image.id}`, "Title", "Changed"],
    [`/documents/${document.id}`, "Title", "Changed"],
    [await cms.snippet("movies", { Name: "Solaris" }), "Name", "Changed"],
  ]) {
    await page.goto(`.${path}`);
    const field = page.getByRole("textbox", { name: new RegExp(`^${label}( \\(required\\))?$`) });
    await field.fill(text);
    await save(page).click();
    await expect(unsaved(page), path).toBeHidden();
    await page.reload();
    await expect(field, path).toHaveValue(text);
  }
});

test("a value that the server corrects is shown", async ({ page, cms }) => {
  const { id } = await cms.send("POST", "/users", { email: "trim@example.com", password: "secret123", first_name: "Ann" });
  await page.goto(`./users/${id}`);
  const name = page.getByLabel("First name");
  await name.fill("Ann  ");
  await saveKey(page);
  await expect(page.getByText("Account saved")).toBeVisible();
  await expect(name).toHaveValue("Ann");
});

test("text typed while an entry is saved stays an unsaved edit", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Mirror" });
  await page.goto(`.${path}`);
  const { held, release } = await holdSaves(page);
  await page.getByLabel("Name").fill("Mirror 2");
  await saveKey(page);
  await held;
  await page.keyboard.type("x");
  release();
  await expect(page.getByText("Entry saved")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Mirror 2", exact: true })).toBeVisible();
  await expect(page.getByLabel("Name")).toHaveValue("Mirror 2x");
  await expect(unsaved(page)).toBeVisible();
  expect(await cms.field(path, "Name")).toBe("Mirror 2");
});

test("a new record opens once it is made", async ({ page }) => {
  await page.goto("./snippets/movies");
  await page.getByRole("button", { name: "New entry" }).first().click();
  await page.getByLabel("Name").fill("Nostalghia");
  await page.getByRole("button", { name: "Create entry" }).click();
  await expect(page).toHaveURL(/\/movies\/\d+$/);
  await expect(page.getByRole("heading", { name: "Nostalghia" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Breadcrumbs" }).getByRole("listitem")).toHaveText(["Movies", "Nostalghia"]);
  await page.getByRole("button", { name: "New entry" }).click();
  await expect(page.getByLabel("Name")).toHaveValue("");
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(/\/movies$/);
});

test("a new group gets its identifier from its name, and keeps its form open when that changes", async ({ page }) => {
  const identifier = page.getByRole("textbox", { name: /^Identifier/ });
  await page.goto("./settings/groups/new");
  await page.getByRole("textbox", { name: /^Name/ }).fill("Night writers");
  await expect(identifier).toHaveValue("night-writers");
  await page.getByRole("checkbox", { name: "Change the content of existing pages." }).check({ force: true });
  await expect(page.getByRole("checkbox", { name: "See the page tree and open pages." })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Sign in to the admin." })).toBeChecked();
  await page.getByRole("button", { name: "Create group" }).click();
  await expect(page).toHaveURL(/\/groups\/night-writers$/);
  await identifier.fill("authors");
  await save(page).click();
  await expect(page).toHaveURL(/\/groups\/authors$/);
  await expect(identifier).toHaveValue("authors");
  await expect(unsaved(page)).toBeHidden();
});

test("a text says how much room is left", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "Short" }) })}`);
  const block = page.getByRole("listitem").filter({ has: page.getByRole("textbox", { name: "Char" }) });
  await expect(block.getByText(/left|too many/)).toBeHidden();
  await block.getByRole("textbox").fill("a".repeat(195));
  await expect(block.getByText("5 characters left")).toBeVisible();
  await block.getByRole("textbox").fill("a".repeat(201));
  await expect(block.getByText("1 character too many")).toBeVisible();
});

test("a record that is not there leads back to its list", async ({ page }) => {
  for (const [path, noun, back] of [
    ["settings/nothing", "setting", /\/settings$/],
    ["settings/sites/999", "site", /\/sites$/],
    ["settings/groups/nobody", "group", /\/groups$/],
    ["settings/redirects/999", "redirect", /\/redirects$/],
    ["snippets/movies/999", "entry", /\/movies$/],
    ["users/999", "account", /\/users$/],
  ] as const) {
    await page.goto(`./${path}`);
    await expect(page.getByText(`This ${noun} does not exist`)).toBeVisible();
    await page.getByRole("button", { name: "Back" }).click();
    await expect(page).toHaveURL(back);
  }
});

test("a record that did not arrive can be asked for again", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Late" });
  await page.route(`**/admin/api${path}`, (route) => route.abort(), { times: 1 });
  await page.goto(`.${path}`);
  await expect(page.getByText("The entry could not be loaded")).toBeVisible();
  await page.getByRole("button", { name: "Try again" }).click();
  await expect(page.getByLabel("Name")).toHaveValue("Late");
});

test("an error goes away once a save works", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const error = page.getByText("Title and slug are required.");
  await title(page).fill(" ");
  await saveKey(page);
  await expect(error).toBeVisible();
  await title(page).fill("Better");
  await saveDraft(page);
  await expect(page.getByRole("heading", { name: "Better" })).toBeVisible();
  await expect(error).toBeHidden();
});

test("a dismissed error comes back when it happens again", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const error = page.getByText("Title and slug are required.");
  for (const text of [" ", "  "]) {
    await title(page).fill(text);
    await saveKey(page);
    await expect(error).toBeVisible();
    await page.getByRole("button", { name: "Dismiss" }).click();
    await expect(error).toBeHidden();
  }
});

test("at the end of a long form the reason of a refusal is in view, and messages do not cover the buttons", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 700 });
  await page.goto(`.${await cms.page()}`);
  await title(page).fill(" ");
  await page.mouse.wheel(0, 5000);
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByRole("alert")).toBeInViewport({ ratio: 1 });
  await expect(title(page)).toBeFocused();
  await expect(title(page)).toBeInViewport({ ratio: 1 });
  await title(page).fill("Better");
  await saveDraft(page);
  const bar = await page.locator(".action-bar").boundingBox();
  const bottom = async () => {
    const message = await page.getByText("Draft saved").boundingBox();
    return message!.y + message!.height;
  };
  await expect.poll(bottom).toBeLessThan(bar!.y); // it slides in
});

for (const [name, label, typed] of [
  ["Ctrl+S saves the number that is being typed", "Rating", "4"],
  ["a decimal is not rounded", "Price", "12.34567"],
]) {
  test(name, async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    await number(page, label).fill(typed);
    await saveDraft(page);
    await expect(number(page, label)).toHaveValue(typed);
    expect(await cms.field(path, label.toLowerCase())).toBe(typed);
  });
}

test("a whole number takes no decimals", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  const rating = number(page, "Rating");
  await rating.clear();
  await rating.pressSequentially("2.4");
  await expect(rating).toHaveValue("24");
});

test("a number outside its range is shown as it is", async ({ page, cms }) => {
  const { id } = await cms.send("POST", "/pages", { parent: "1", content_type: "models.Article", title: "Unrated", slug: "unrated" });
  await page.goto(`./pages/${id}`);
  await expect(number(page, "Rating")).toHaveValue("0");
});

test("a number out of range is explained", async ({ page, cms }) => {
  await page.goto(`.${await cms.snippet("movies", { Name: "Stalker" })}`);
  await number(page, "Stars").fill("7");
  await save(page).click();
  await expect(page.getByText("must be at most 5")).toBeVisible();
});

test("a decimal does not block the save button", async ({ page, cms }) => {
  const path = await cms.snippet("movies", { Name: "Solaris" });
  await page.goto(`.${path}`);
  await expect(number(page, "Stars")).toHaveValue("");
  await number(page, "Price").fill("1.5");
  await save(page).click();
  await expect(page.getByText("Entry saved")).toBeVisible();
  expect(await cms.field(path, "Price")).toBe("1.5");
});

test("the year of a date can be typed again", async ({ page, cms }) => {
  const path = await cms.page({ starts: "2024-03-14" });
  await page.goto(`.${path}`);
  await page.getByRole("spinbutton", { name: /^year/ }).pressSequentially("2025");
  await saveDraft(page);
  expect(await cms.field(path, "starts")).toMatch(/^2025-03-14/);
});

test("an old block shows what is stored, not today's default", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "struct.card", value: { title: "Old" } }) })}`);
  const card = page.getByRole("listitem").filter({ hasText: "Tone" });
  await expect(card.getByRole("textbox", { name: "Title" })).toHaveValue("Old");
  await expect(card.getByRole("textbox", { name: "Tone" })).toHaveValue("");
});

test("a block whose type is gone can be removed", async ({ page, cms }) => {
  const { rows } = await cms.send("GET", "/pages?flat=true&q=Old%20blocks");
  const path = `/pages/${rows[0].id}`;
  await page.goto(`.${path}`);
  await page.getByRole("listitem").filter({ hasText: "Unknown block type “gone”" }).getByRole("button", { name: "Remove block" }).click();
  await expect(unsaved(page)).toBeVisible();
  await saveDraft(page);
  expect(await blocks(cms, path)).toEqual([{ type: "char", value: "Stays" }]);
});

test("blocks can be reordered with a finger", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "char", value: "one" }, { type: "char", value: "two" }) });
  await page.goto(`.${path}`);
  await expect(number(page, "Price")).toBeVisible();
  const grips = page.getByTitle("Drag to reorder");
  await grips.first().evaluate((grip) => grip.scrollIntoView({ block: "center" }));
  const [from, to] = await grips.evaluateAll((all) => all.map((grip) => grip.getBoundingClientRect()).map((r) => ({ x: r.x + r.width / 2, y: r.y + r.height / 2 })));
  const session = await page.context().newCDPSession(page);
  const touch = (type: "touchStart" | "touchMove" | "touchEnd", ...touchPoints: { x: number; y: number }[]) =>
    session.send("Input.dispatchTouchEvent", { type, touchPoints });
  const shown = () => page.getByRole("textbox", { name: "Char" }).evaluateAll((all) => all.map((input) => (input as HTMLInputElement).value));

  await touch("touchStart", from);
  for (let i = 1; i <= 10; i++) await touch("touchMove", { x: from.x, y: from.y + ((to.y - from.y + 60) * i) / 10 });
  await expect.poll(shown).toEqual(["two", "one"]);
  await touch("touchEnd");
  await saveDraft(page);
  expect((await blocks(cms, path)).map((b: { value: string }) => b.value)).toEqual(["two", "one"]);
});

test("the blocks below a text that grows do not twitch", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "rich_text", value: "<p>One</p>" }, { type: "char", value: "two" }) })}`);
  await page.getByText("One", { exact: true }).click();
  const tops = await page.evaluateHandle(() => {
    const seen: number[] = [];
    const look = () => {
      seen.push(document.querySelectorAll("[data-block-card]")[1].getBoundingClientRect().top + scrollY);
      requestAnimationFrame(look);
    };
    look();
    return seen;
  });
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press("Enter");
    await page.keyboard.type("more");
  }
  const seen = await tops.jsonValue();
  expect(seen.at(-1)).toBeGreaterThan(seen[0]);
  expect(seen).toEqual([...seen].sort((a, b) => a - b));
});

test("when the session ends, unsaved edits survive signing in again", async ({ page, context, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await title(page).fill("Written for an hour");
  await context.clearCookies();
  await saveKey(page);
  const dialog = page.getByRole("dialog", { name: "You have been signed out" });
  const password = dialog.getByRole("textbox", { name: /^Password/ });
  await expect(password).toBeFocused();
  await password.fill("wrong");
  await page.keyboard.press("Enter");
  await expect(dialog.getByRole("alert")).toHaveText("Invalid credentials or inactive account.");
  await password.fill("secret123");
  await dialog.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("You are signed in again. Your edits are not saved yet")).toBeVisible();
  await expect(title(page)).toHaveValue("Written for an hour");
  await expect(page.getByRole("alert")).toHaveCount(0);
  await saveDraft(page);
  expect(await cms.field(path, "title")).toBe("Written for an hour");
});

test("without unsaved edits the sign-in screen opens when the session has ended", async ({ page, context, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await expect(title(page)).toBeVisible();
  await context.clearCookies();
  await page.getByRole("button", { name: "History" }).click();
  await expect(page).toHaveURL(/\/admin\/login$/);
  await page.getByLabel("Email").fill("admin@example.com");
  await page.getByLabel("Password", { exact: true }).fill("secret123");
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/pages\/\d+\/revisions$/);
});

test("signing in again keeps what is typed in a dialog, and the kind of session", async ({ page, context, cms }) => {
  const path = await cms.page();
  await context.clearCookies();
  await page.goto(`.${path}`);
  await page.getByLabel("Email").fill("admin@example.com");
  await page.getByLabel("Password", { exact: true }).fill("secret123");
  await page.getByText("Remember me").click();
  await page.getByRole("button", { name: "Sign in" }).click();
  const lasts = async () => (await context.cookies()).find((cookie) => cookie.name === "gotail_session")!.expires;
  await expect(title(page)).toBeVisible();
  expect(await lasts()).toBe(-1); // until the browser is closed
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: "Submit for review" }).click();
  const note = page.getByRole("textbox", { name: /^Note/ });
  await note.fill("Please check the times");
  await context.clearCookies();
  await page.getByRole("button", { name: "Submit" }).click();
  const dialog = page.getByRole("dialog", { name: "You have been signed out" });
  await dialog.getByLabel("Password", { exact: true }).fill("secret123");
  await dialog.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByText("You are signed in again.")).toBeVisible();
  expect(await lasts()).toBe(-1);
  await expect(note).toHaveValue("Please check the times");
  await page.getByRole("button", { name: "Submit" }).click();
  await expect(page.getByText("Submitted for review")).toBeVisible();
  await cms.send("DELETE", path); // or it is counted as waiting in another test
});
