// Images that go into a rich text without a detour: files are dropped, and what was copied is pasted.
import type { Page } from "@playwright/test";
import { editor, expect, holdAnswers, parts, PNG, saveDraft, saveKey, test, WIDE, type CMS } from "./site";

type Piece = { name: string; type?: string; data?: Buffer };

// give does what the browser does with a paste, and with a drop at the words that at says.
async function give(page: Page, how: "paste" | "drop", files: Piece[], { html = "", at = "Text", box = editor(page) } = {}) {
  const pieces = files.map(({ name, type = "image/png", data = PNG }) => ({ name, type, data: data.toString("base64") }));
  await box.evaluate(
    (el, { how, pieces, html, at }) => {
      const data = new DataTransfer();
      if (html) data.setData("text/html", html);
      for (const { name, type, data: text } of pieces) data.items.add(new File([Uint8Array.from(atob(text), (c) => c.charCodeAt(0))], name, { type }));
      const init = { bubbles: true, cancelable: true };
      if (how === "paste") return void el.dispatchEvent(new ClipboardEvent("paste", { ...init, clipboardData: data }));
      const line = [...el.querySelectorAll("p, h2")].find((line) => line.textContent!.includes(at))!;
      const words = document.createRange();
      words.selectNodeContents(line);
      const { right, top, height } = words.getBoundingClientRect();
      el.dispatchEvent(new DragEvent("drop", { ...init, dataTransfer: data, clientX: right + 1, clientY: top + height / 2 }));
    },
    { how, pieces, html, at }
  );
}

const newest = async (cms: CMS) => (await cms.send("GET", "/media")).images[0] as { id: number; title: string; file_url: string };
const images = (page: Page) => editor(page).locator("img:not(.ProseMirror-separator)");

const waiting = (page: Page) => page.getByText(/^Waiting for \d+ images? to arrive/);

async function publish(page: Page) {
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /^Publish(?! later)/ }).click();
}

test("a dropped image is in the text at once, one can go on writing while it is uploaded, and a save waits for it", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>One</p><p>Two</p>" });
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "harbour.png", data: WIDE }], { at: "One" });
  await expect(images(page)).toHaveAttribute("src", /^blob:/);
  await expect(page.getByText("Uploading 1 image…")).toBeVisible();
  await expect(page.getByRole("button", { name: "Edit the HTML" })).toBeDisabled();
  await editor(page).getByText("Two").click();
  await page.keyboard.press("End");
  await page.keyboard.type(" three");
  await saveKey(page);
  await expect(waiting(page)).toHaveText("Waiting for 1 image to arrive…");
  await page.keyboard.type(" four");
  expect(await cms.field(path, "body")).toBe("<p>One</p><p>Two</p>");

  release();
  await expect(page.getByText("Draft saved")).toBeVisible();
  await expect(waiting(page)).toHaveCount(0);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await expect(page.getByText("4 words")).toBeVisible();
  const { id, title } = await newest(cms);
  expect(title).toBe("harbour");
  expect(await cms.field(path, "body")).toBe(`<p>One<img src="image:${id}"></p><p>Two three four</p>`);
});

test("a page that is published at once has the images that were still on their way", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }, { name: "two.png", data: WIDE }]);
  await expect(images(page)).toHaveCount(2);
  await publish(page);
  await expect(waiting(page)).toHaveText("Waiting for 2 images to arrive…");
  release();
  await expect(page.getByText("Page published")).toBeVisible();
  expect(await cms.field(path, "body")).toMatch(/^<p>Text<img src="image:\d+"><img src="image:\d+"><\/p>$/);
  expect((await cms.send("GET", path)).page.has_unpublished_changes).toBeFalsy();
});

test("a refused image stops the publishing that waits for it, and the rest of the text stays", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "broken.png", data: Buffer.from("no image") }]);
  await page.getByRole("textbox", { name: "Headline" }).fill("Fog in the harbour");
  await publish(page);
  await expect(waiting(page)).toBeVisible();
  release();
  await expect(page.getByText("broken.png was not uploaded")).toBeVisible();
  await expect(page.getByRole("alert").getByText("An image was not uploaded, so nothing has been saved yet.")).toBeVisible();
  await expect(page.getByRole("textbox", { name: "Headline" })).toHaveValue("Fog in the harbour");
  expect((await cms.send("GET", path)).page.live).toBe(false);
  await publish(page);
  await expect(page.getByText("Page published")).toBeVisible();
  expect(await cms.field(path, "headline")).toBe("Fog in the harbour");
});

test("whoever discards the edits while publishing waits for an image has published nothing", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }]);
  await page.getByRole("textbox", { name: "Headline" }).fill("Not for visitors");
  await publish(page);
  await expect(waiting(page)).toBeVisible();
  await page.getByRole("navigation", { name: "Admin sections" }).getByRole("link", { name: "Images" }).click();
  await page.getByRole("button", { name: "Discard changes" }).click();
  await expect(page).toHaveURL(/media$/);
  const uploaded = page.waitForResponse("**/admin/api/media/upload");
  release();
  await uploaded;
  await page.waitForTimeout(500); // so long would a page that goes online all the same take
  await expect(page.getByText("Page published")).toHaveCount(0);
  expect((await cms.send("GET", path)).page.live).toBe(false);
  expect(await cms.field(path, "headline")).not.toBe("Not for visitors");
});

test("Cancel in a dialog also ends its wait for an image, and the edits can be saved after it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }]);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /^Submit for review/ }).click();
  const dialog = page.getByRole("dialog", { name: "Submit for review?" });
  await dialog.getByRole("button", { name: "Submit" }).click();
  await expect(waiting(page)).toBeAttached();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(waiting(page)).toHaveCount(0);
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeVisible();
  release();
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  await expect(page.getByText("Submitted for review")).toHaveCount(0);
  expect((await cms.send("GET", path)).review).toBeFalsy();
  expect(await cms.field(path, "body")).toMatch(/^<p>Text<img src="image:\d+"><\/p>$/);
});

test("Cancel also ends the wait of a reviewer who sends a page back", async ({ page, cms, playwright, site, baseURL }) => {
  await cms.send("POST", "/users", { email: "yann@example.com", password: "secret123", role: "editor", is_active: "1" });
  const path = await cms.page();
  const yann = await playwright.request.newContext({ baseURL, storageState: await site.signIn("yann@example.com") });
  expect((await yann.post(`api${path}/submit`, { data: { note: "Please look" } })).ok()).toBe(true);
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }]);
  await page.getByRole("button", { name: /^Send back/ }).first().click();
  const dialog = page.getByRole("dialog", { name: "Send it back?" });
  await dialog.getByRole("textbox").fill("Not this one");
  await dialog.getByRole("button", { name: "Send back" }).click();
  await expect(waiting(page)).toBeAttached();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(waiting(page)).toHaveCount(0);
  release();
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  expect((await cms.send("GET", path)).review.status).toBe("waiting");
});

test("whoever keeps their edits beside those of somebody else also keeps an image that is on its way", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>Text</p>" });
  await page.clock.install();
  await page.goto(`.${path}`);
  await expect(editor(page)).toContainText("Text");
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }]);
  await expect(images(page)).toHaveCount(1);
  const { fields } = await cms.send("GET", path);
  await cms.send("PUT", path, { ...Object.fromEntries(fields.map((f: { name: string; value?: string }) => [f.name, f.value ?? ""])), headline: "From somebody else" });
  await page.mouse.move(210, 200);
  await page.clock.fastForward(21_000);
  await page.getByRole("button", { name: "See what changed" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByText("Waiting for 1 image to arrive…")).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Keep my edits" })).toBeDisabled();
  release();
  await expect(dialog.getByText("None of this touches your edits.")).toBeVisible();
  await dialog.getByRole("button", { name: "Keep my edits" }).click();
  await expect(images(page)).toHaveCount(1);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toMatch(/^<p>Text<img src="image:\d+"><\/p>$/);
  expect(await cms.field(path, "headline")).toBe("From somebody else");
});

test("an image that somebody takes out of the text again is not waited for", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "broken.png", data: Buffer.from("no image") }]);
  await page.getByRole("textbox", { name: "Headline" }).fill("Fog");
  await saveKey(page);
  await expect(waiting(page)).toBeVisible();
  await editor(page).click();
  await page.keyboard.press("Control+z");
  await expect(images(page)).toHaveCount(0);
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "headline")).toBe("Fog");
  release();
  await expect(page.getByText("broken.png was not uploaded")).toBeVisible();
  await expect(page.getByText("An image was not uploaded, so nothing has been saved yet.")).toHaveCount(0);
});

test("the dialog for a new snippet says that it waits for an image", async ({ page }) => {
  await page.goto("./snippets/movies/new");
  await page.getByRole("button", { name: "Choose", exact: true }).click();
  const dialog = page.getByRole("dialog");
  const add = dialog.getByRole("button", { name: "Save and select" });
  await dialog.getByRole("button", { name: "New entry" }).click();
  await dialog.getByRole("textbox", { name: "Name" }).fill("Ada");
  const bio = dialog.getByRole("textbox", { name: "Bio" });
  await bio.fill("She paints");
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "one.png" }], { at: "She paints", box: bio });
  await add.click();
  await expect(waiting(page)).toHaveText("Waiting for 1 image to arrive…");
  await expect(add).toHaveAttribute("data-pending", "true");
  release();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Ada", { exact: true })).toBeVisible();
});

test("a screenshot is pasted where the caret is, and Undo takes it out again", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>Before after</p>" });
  await page.goto(`.${path}`);
  await editor(page).getByText("Before after").click();
  await page.waitForTimeout(250); // for 200 ms after it got the focus, ProseMirror undoes a jump to the start as a mistake of Chrome
  await page.keyboard.press("Home");
  for (let i = 0; i < "Before".length; i++) await page.keyboard.press("ArrowRight");
  await give(page, "paste", [{ name: "image.png" }]);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  const { id, title } = await newest(cms);
  expect(title).toBe("Pasted image");
  await page.keyboard.type(" and");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>Before<img src="image:${id}"> and after</p>`);

  await page.keyboard.press("Control+z");
  await page.keyboard.press("Control+z");
  await expect(images(page)).toHaveCount(0);
  await page.keyboard.press("Control+Shift+z");
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await page.keyboard.press("Control+z");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>Before after</p>");
});

test("several files keep their order, and one that is refused goes with a word about it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await give(page, "drop", [{ name: "one.png" }, { name: "broken.png", data: Buffer.from("no image") }, { name: "two.png", data: WIDE }, { name: "menu.pdf", type: "application/pdf" }]);
  await expect(page.getByText("Only images can be put here. Use the link button for other files.")).toBeVisible();
  await expect(page.getByText("broken.png was not uploaded")).toBeVisible();
  await expect(page.getByText("This is not a JPEG, PNG, GIF, WebP or SVG image.")).toBeVisible();
  await expect(images(page)).toHaveCount(2);
  await expect(images(page).last()).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  const { images: stored } = await cms.send("GET", "/media");
  const idOf = (title: string) => stored.find((image: { title: string }) => image.title === title).id;
  expect(await cms.field(path, "body")).toBe(`<p>Text<img src="image:${idOf("one")}"><img src="image:${idOf("two")}"></p>`);
});

test("an image that was copied from a website is stored here, and the picture of a table that Excel adds is not", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).click();
  await page.keyboard.press("End");
  await give(page, "paste", [{ name: "image.png" }], { html: `<meta charset="utf-8"><img src="https://example.com/crane.png" alt="A crane">` });
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await give(page, "paste", [{ name: "image.png" }], { html: "<table><tr><td>Adult</td><td>12</td></tr></table>" });
  await expect(editor(page).locator("td")).toHaveText(["Adult", "12"]);
  await expect(images(page)).toHaveCount(1);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("the images of a pasted text come along if they are in it, and a message says when they are not", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await give(page, "paste", [], { html: `<p>Look: <img alt="The quay" src="data:image/png;base64,${PNG.toString("base64")}"> here</p>` });
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await saveDraft(page);
  const { id, title } = await newest(cms);
  expect(title).toBe("The quay");
  expect(await cms.field(path, "body")).toBe(`<p>Look: <img src="image:${id}" alt="The quay"> here</p>`);
  await give(page, "paste", [], { html: `<p>Word<img src="file:///C:/Temp/image001.png"></p>` });
  await expect(page.getByText("The images of that text were left out. Copy each of them by itself, or drop their files here.")).toBeVisible();
  await expect(images(page)).toHaveCount(1);
});

test("an image that comes along with a passage of the site is the one of the library", async ({ page, cms, site }) => {
  await cms.image("quay.png", WIDE);
  const { id, file_url } = await newest(cms);
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await give(page, "paste", [], { html: `<p>See <img src="${site.url}${file_url}" alt="The quay" width="400" height="200"> there</p>` });
  await expect(images(page)).toHaveAttribute("src", `${site.url}${file_url}`);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See <img src="image:${id}" alt="The quay"> there</p>`);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//); // the text on the screen has it as well
  await editor(page).getByText("there").click();
  await page.keyboard.press("End");
  await page.keyboard.type("!");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See <img src="image:${id}" alt="The quay"> there!</p>`);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("an image that is moved within the text is not uploaded again", async ({ page, cms }) => {
  const image = await cms.image("quay.png", WIDE);
  const path = await cms.page({ body: `<p>One</p><p><img src="image:${image.split("/").at(-1)}"></p><p>Last words</p>` });
  await page.goto(`.${path}`);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  await images(page).dragTo(editor(page).getByText("Last words"));
  await expect(editor(page).locator("p").filter({ hasText: "Last words" }).locator("img:not(.ProseMirror-separator)")).toHaveCount(1);
  expect((await cms.send("GET", "/media")).total).toBe(1);
});

test("an image that is dragged into another text of the page is moved there, unless that takes none", async ({ page, cms }) => {
  const id = (await cms.image("quay.png", WIDE)).split("/").at(-1);
  const path = await cms.page({ body: `<p>One</p><p><img src="image:${id}"></p>`, parts: parts({ type: "rich_text", value: "<p>In a block</p>" }, { type: "struct.short", value: { line: "<p>Short text</p>" } }) });
  await page.goto(`.${path}`);
  await expect(images(page)).toHaveAttribute("src", /^\/media\//);
  const [block, short] = ["In a block", "Short text"].map((words) => page.locator("[data-block-card] .ProseMirror", { hasText: words }));
  await images(page).dragTo(short.getByText("Short text"));
  await expect(images(page)).toHaveCount(1);
  await images(page).dragTo(block.getByText("In a block"));
  await expect(images(page)).toHaveCount(0);
  await expect(block.locator("img:not(.ProseMirror-separator)")).toHaveCount(1);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>One</p>");
  expect(await cms.field(path, "parts")).toContain(`image:${id}`);
});

test("a file does not take the browser away, whatever it is and whoever drops it", async ({ browser, page, cms, site }) => {
  await cms.send("POST", "/roles", { name: "writers", display_name: "Writers", permissions: ["admin:access", "page:view", "page:edit", "media:view"] });
  await cms.send("POST", "/users", { email: "yann@example.com", password: "secret123", role: "writers", is_active: "1" });
  const path = await cms.page();
  const context = await browser.newContext({ baseURL: `${site.url}/admin/`, storageState: await site.signIn("yann@example.com") });
  const other = await context.newPage();
  await other.goto(`.${path}`);
  await give(other, "drop", [{ name: "quay.png" }]);
  await expect(other.getByText("Your group may not upload images.")).toBeVisible();
  await expect(images(other)).toHaveCount(0);
  await context.close();
  await page.goto(`.${path}`);
  await give(page, "drop", [{ name: "menu.pdf", type: "application/pdf" }]);
  await expect(page.getByText("Only images can be put here. Use the link button for other files.")).toBeVisible();
  // Nor one that misses the text.
  const isKeptOut = await page.getByRole("textbox", { name: "Title" }).evaluate((el) => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File(["x"], "a.png"));
    return ["dragover", "drop"].map((kind) => !el.dispatchEvent(new DragEvent(kind, { dataTransfer, bubbles: true, cancelable: true })));
  });
  expect(isKeptOut).toEqual([true, true]);
});

test("Discard draft also takes back an image that is still on its way", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>Text</p>" }, "2");
  await cms.send("POST", `${path}/publish`, {});
  await page.goto(`.${path}`);
  await page.getByRole("textbox", { name: "Headline" }).fill("A draft");
  await saveDraft(page);
  const release = await holdAnswers(page, "**/admin/api/media/upload");
  await give(page, "drop", [{ name: "quay.png" }]);
  await expect(images(page)).toHaveCount(1);
  await page.getByRole("button", { name: "Publishing actions" }).click();
  await page.getByRole("menuitem", { name: /^Discard draft/ }).click();
  await page.getByRole("alertdialog", { name: "Discard the draft?" }).getByRole("button", { name: "Discard draft" }).click();
  await expect(page.getByText("Draft discarded")).toBeVisible();
  await expect(images(page)).toHaveCount(0);
  const arrived = page.waitForResponse("**/admin/api/media/upload");
  release();
  await arrived;
  await expect(page.getByText("Uploading 1 image…")).toHaveCount(0);
  await expect(images(page)).toHaveCount(0);
  await expect(page.getByText("Unsaved edits", { exact: true })).toBeHidden();
});
