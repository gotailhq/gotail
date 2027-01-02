import type { Locator, Page } from "@playwright/test";
import { editor, expect, parts, PNG, saveDraft, test, WIDE } from "./site";

const button = (page: Page | Locator, name: string) => page.getByRole("button", { name, exact: true });
const linkDialog = (page: Page) => page.getByRole("dialog", { name: /link$/ });
const isDirty = (page: Page) => page.getByText("Unsaved edits", { exact: true });

async function paste(page: Page, html: string) {
  await editor(page).evaluate((el, html) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/html", html);
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
  }, html);
}

test("what is written with the buttons and the keyboard is stored as plain HTML", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await button(page, "Heading 2").click();
  await page.keyboard.type("Hours\nWe are ");
  await page.keyboard.press("Control+b");
  await page.keyboard.type("open");
  await page.keyboard.press("Control+b");
  await page.keyboard.type(" on\n- Monday\nTuesday\n\nand **sometimes** more");
  await expect(page.getByText("10 words")).toBeVisible();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<h2>Hours</h2><p>We are <strong>open</strong> on</p><ul><li>Monday</li><li>Tuesday</li></ul><p>and <strong>sometimes</strong> more</p>");
});

const toolbar = (page: Page) => page.getByRole("toolbar", { name: "Formatting of Body" });

test("the toolbar is one line, and a menu has the tools that do not fit", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  const more = button(toolbar(page), "More tools");
  const height = async () => (await toolbar(page).boundingBox())!.height;
  const oneLine = await height();
  await expect(button(toolbar(page), "Table")).toBeVisible();
  await page.setViewportSize({ width: 660, height: 900 });
  await expect(button(toolbar(page), "Table")).toBeHidden();
  expect(await height()).toBe(oneLine);

  await editor(page).getByText("Text").selectText();
  await more.click();
  await page.getByRole("menuitemcheckbox", { name: "Strikethrough" }).click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.press("End");
  await page.keyboard.type("ing");
  await more.click();
  await expect(page.getByRole("menuitemcheckbox", { name: "Strikethrough", checked: true })).toBeVisible();
  await page.getByRole("menuitem", { name: "Clear formatting" }).click();
  await button(toolbar(page), "Bold").click();
  await page.keyboard.type("!");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>Texting<strong>!</strong></p>");
});

test("a text offers only the features that the project has chosen", async ({ page, cms }) => {
  const path = await cms.page({ parts: parts({ type: "struct.short", value: { line: "<p>Hours</p>" } }) });
  await page.goto(`.${path}`);
  const bar = page.getByRole("toolbar", { name: "Formatting of Line" });
  await expect(bar).toBeVisible();
  const tools = await bar.getByRole("button").evaluateAll((all) => all.map((button) => button.getAttribute("aria-label")));
  expect(tools).toEqual(["Undo", "Redo", "Bold", "Link", "Bulleted list", "Clear formatting", "Add a signature"]); // of three actions
  const text = page.getByRole("textbox", { name: "Line", exact: true });
  await text.getByText("Hours").selectText();
  await expect(page.locator(".rich-text-bubble").getByRole("button")).toHaveCount(2);
  await page.keyboard.press("Control+i");
  await page.keyboard.press("Control+b");
  await page.keyboard.press("End");
  await page.keyboard.press("Enter");
  await page.keyboard.press("Control+b");
  await page.keyboard.type("## Two\n- Three");
  await text.evaluate((el) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData("text/html", "<h2>Four</h2><table><tr><td>five</td><td><i>six</i></td></tr></table>");
    el.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
  });
  await saveDraft(page);
  const [{ value }] = JSON.parse(await cms.field(path, "parts")).items;
  expect(value.line).toBe("<p><strong>Hours</strong></p><p>## Two</p><ul><li><p>ThreeFour</p><p>five</p><p>six</p></li></ul>");
  await expect(page.getByRole("button", { name: "Edit the HTML" })).toHaveCount(1); // that of Body
});

test("a phone scrolls the toolbar", async ({ page, cms }) => {
  await page.setViewportSize({ width: 375, height: 700 });
  const path = await cms.page();
  await page.goto(`.${path}`);
  await expect(button(toolbar(page), "More tools")).toHaveCount(0);
  await expect(button(toolbar(page), "Code")).not.toBeInViewport();
  await toolbar(page).hover();
  await page.mouse.wheel(1000, 0);
  await expect(button(toolbar(page), "Code")).toBeInViewport({ ratio: 1 });
  await editor(page).getByText("Text").selectText();
  await button(toolbar(page), "Code").click();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p><code>Text</code></p>");
});

test("a text that somebody has written by hand is not touched by opening it", async ({ page, cms }) => {
  const html = `<div class="intro">One <b>two</b></div>\n<h1>Three</h1>`;
  const path = await cms.page({ body: html });
  await page.goto(`.${path}`);
  await editor(page).getByText("Three").click();
  await page.keyboard.press("ArrowLeft");
  await expect(isDirty(page)).toBeHidden();
  await page.keyboard.type("x");
  await page.keyboard.press("Backspace");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>One <strong>two</strong></p><h2>Three</h2>");
});

for (const [typed, link] of [
  ["example.com/a", "https://example.com/a"],
  ["/about/", "/about/"],
  ["a@example.com", "mailto:a@example.com"],
  ["https://b.example", "https://b.example"],
  ["#prices", "#prices"],
]) {
  test(`a link typed as ${typed} leads to ${link}`, async ({ page, cms }) => {
    const path = await cms.page();
    await page.goto(`.${path}`);
    await editor(page).getByText("Text").selectText();
    await button(page.getByRole("toolbar"), "Link").click();
    await linkDialog(page).getByRole("radio", { name: "Address" }).click();
    await linkDialog(page).getByLabel("Address", { exact: true }).last().fill(typed);
    await page.keyboard.press("Enter");
    await saveDraft(page);
    expect(await cms.field(path, "body")).toBe(`<p><a href="${link}">Text</a></p>`);
  });
}

test("a link leads to a page and not to its address, and can be changed and removed", async ({ page, cms }) => {
  const [first, second] = [await cms.page(), await cms.page()];
  const [firstTitle, secondTitle] = [await cms.field(first, "title"), await cms.field(second, "title")];
  const path = await cms.page({ body: "<p>See </p>" });
  await page.goto(`.${path}`);
  const choose = async (title: string, action: string) => {
    await linkDialog(page).getByRole("searchbox").fill(title);
    await expect(linkDialog(page).getByRole("navigation", { name: "Page location" })).toHaveCount(0); // the result has replaced the tree
    await linkDialog(page).getByRole("button", { name: title, exact: true }).click();
    await linkDialog(page).getByRole("button", { name: action }).click();
    await expect(linkDialog(page)).toHaveCount(0);
  };
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type(" ");
  await button(page.getByRole("toolbar"), "Link").click();
  await choose(firstTitle, "Insert link");
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type(" and more");
  await saveDraft(page);
  const id = (path: string) => path.split("/").at(-1);
  expect(await cms.field(path, "body")).toBe(`<p>See <a href="page:${id(first)}">${firstTitle}</a> and more</p>`);

  await editor(page).getByRole("link").click();
  await button(page, "Change link").click();
  await choose(secondTitle, "Change link");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See <a href="page:${id(second)}">${firstTitle}</a> and more</p>`);

  await cms.send("DELETE", second);
  await page.reload();
  await editor(page).getByText(firstTitle).click();
  await expect(page.getByText("This page was deleted")).toBeVisible();
  await button(page, "Remove link").click();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>See ${firstTitle} and more</p>`);
});

test("the dialog for links takes what a visitor can open, and says so about anything else", async ({ page, cms }) => {
  const path = await cms.page({ body: "<p>Words</p>" });
  await page.goto(`.${path}`);
  await editor(page).getByText("Words").dblclick();
  await button(page, "Link").first().click();
  const dialog = page.getByRole("dialog", { name: "Insert link" });
  await dialog.getByRole("radio", { name: "Address" }).click();
  const address = dialog.getByLabel("Address", { exact: true }).last();
  await address.fill("whatsapp://send?text=x");
  await page.keyboard.press("Enter");
  await expect(dialog.getByText("“whatsapp:” does not work here. An address can begin with https://, http://, mailto: or tel:.")).toBeVisible();
  await address.fill("https://");
  await page.keyboard.press("Enter");
  await expect(dialog.getByText("This address is not complete.")).toBeVisible();
  await address.fill("münchen.de/plan der stadt.pdf");
  await page.keyboard.press("Enter");
  await expect(dialog).toHaveCount(0);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe('<p><a href="https://münchen.de/plan%20der%20stadt.pdf">Words</a></p>');
});

test("on a phone the first button that somebody presses works, whatever the text ends with", async ({ browser, site, cms, baseURL }) => {
  const phone = await browser.newContext({ baseURL, storageState: await site.signIn("admin@example.com"), viewport: { width: 390, height: 800 }, hasTouch: true, userAgent: "Mozilla/5.0 (Linux; Android 16; Pixel 9) Chrome/150.0 Mobile Safari/537.36" });
  const page = await phone.newPage();
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(String(error)));
  const path = await cms.page({ body: "<p>First words</p><ul><li>One</li></ul>" });
  await page.goto(`.${path}`);
  await expect(editor(page)).toContainText("First words");
  await button(page, "Heading 2").tap();
  await expect(editor(page).locator("h2")).toHaveText("First words");
  expect(errors).toEqual([]);
  await phone.close();
});

test("a picture that was moved in one text stays when a file is dropped into another text of the page", async ({ page, cms }) => {
  const image = (await cms.image("quay.png", WIDE)).split("/").at(-1);
  const path = await cms.page({ body: `<p>One</p><p><img src="image:${image}"></p><p>Last words</p>`, parts: parts({ type: "rich_text", value: "<p>In a block</p>" }) });
  await page.goto(`.${path}`);
  const body = editor(page);
  const picture = body.locator("img[src^='/media']");
  await expect(picture).toBeVisible();
  const [from, to] = [(await picture.boundingBox())!, (await body.getByText("Last words").boundingBox())!];
  await page.mouse.move(from.x + 10, from.y + from.height / 2);
  await page.mouse.down();
  await page.mouse.move(to.x + 40, to.y + to.height / 2, { steps: 8 });
  await page.mouse.up();
  await expect(body.locator("p", { hasText: "Last" }).or(body.locator("p", { hasText: "words" })).locator("img[src^='/media']")).toBeVisible();
  const block = page.locator("[contenteditable=true]", { hasText: "In a block" });
  await block.evaluate((el, bytes) => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File([Uint8Array.from(bytes)], "new.png", { type: "image/png" }));
    const { x, y, height } = el.getBoundingClientRect();
    el.dispatchEvent(new DragEvent("drop", { dataTransfer, bubbles: true, cancelable: true, clientX: x + 30, clientY: y + height / 2 }));
  }, [...PNG]);
  await expect(block.locator("img[src^='/media']")).toBeVisible();
  await page.waitForTimeout(100); // Tiptap took the picture out of the other text a moment later
  await expect(picture).toBeVisible();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toContain(`<img src="image:${image}">`);
});

test("an image comes from the library, and gets its own alt text", async ({ page, cms }) => {
  const other = await cms.image("quay.png");
  await page.goto("./media");
  await page.getByLabel("choose files").setInputFiles({ name: "jetty.png", mimeType: "image/png", buffer: PNG });
  await expect(page.getByText("1 image uploaded")).toBeVisible();
  const { id } = (await cms.send("GET", "/media")).images[0];
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).click();
  await page.keyboard.press("Control+End");
  await button(page.getByRole("toolbar"), "Image").click();
  const dialog = page.getByRole("dialog", { name: "Insert image" });
  await dialog.getByRole("option", { name: "jetty" }).click();
  await dialog.getByRole("button", { name: "Insert image" }).click();
  const image = editor(page).locator("img[title=jetty]");
  await expect(image).toHaveJSProperty("complete", true);
  expect(await image.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(1);
  await image.click();
  const alt = page.getByRole("textbox", { name: "Alt text" });
  await alt.click();
  await page.keyboard.type("crane at dawn");
  await page.keyboard.press("Home");
  await page.keyboard.type("A ");
  await expect(alt).toHaveValue("A crane at dawn");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>Text<img src="image:${id}" alt="A crane at dawn"></p>`);

  await image.click();
  await button(page, "Change image").click();
  const change = page.getByRole("dialog", { name: "Change image" });
  await change.getByRole("option", { name: "quay.png" }).click();
  await change.getByRole("button", { name: "Change image" }).click();
  await expect(editor(page).locator("img[title='quay.png']")).toBeVisible();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>Text<img src="image:${other.split("/").at(-1)}"></p>`); // the words were about the other one
});

test("an image that is gone, or that the account may not see, still has a place in the text", async ({ page, cms }) => {
  const path = await cms.page({ body: `<p>Text <img src="image:99999"></p>` });
  await page.goto(`.${path}`);
  const image = editor(page).locator("img.is-gone");
  await expect(image).toHaveAttribute("title", "This image was deleted");
  expect((await image.boundingBox())!.width).toBeGreaterThan(50);
  await page.route("**/admin/api/media?**", (route) => route.fulfill({ status: 403, json: { error: "forbidden" } }));
  await page.reload();
  await expect(editor(page).locator("img:not(.is-gone)[title='image #99999']")).toBeVisible();
});

test("a table is filled with the Tab key, and grows and shrinks", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await button(page.getByRole("toolbar"), "Table").click();
  for (const text of ["Day", "Hours"]) {
    await page.keyboard.type(text);
    await page.keyboard.press("Tab");
  }
  await button(page, "Delete this column").click();
  await editor(page).locator("tr").nth(1).locator("td").first().click();
  await page.keyboard.type("Monday\t9–17");
  await button(page, "Delete this row").click();
  await editor(page).locator("td").first().click();
  await page.keyboard.type("Sunday");
  await button(page, "Add a row below").click();
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(
    "<table><thead><tr><th>Day</th><th>Hours</th></tr></thead><tbody><tr><td>Sunday</td><td></td></tr><tr><td></td><td></td></tr></tbody></table>"
  );
});

const WORD = `<html xmlns:o="urn:schemas-microsoft-com:office:office"><head><style>p.MsoNormal{margin:0} a:link{text-decoration:underline}</style></head><body><!--StartFragment-->
<h1>Times<o:p></o:p></h1><p class=MsoNormal><b>Every</b> <span style='color:red'>hour</span>, <a href="https://example.com/x">see</a><o:p></o:p></p>
<p class=MsoListParagraph style='mso-list:l0 level1 lfo1'><span style='mso-list:Ignore'>·<span>&nbsp; </span></span>Coat<o:p></o:p></p>
<p class=MsoListParagraph style='mso-list:l0 level1 lfo1'><span style='mso-list:Ignore'>·<span>&nbsp; </span></span>Hat<o:p></o:p></p><!--EndFragment--></body></html>`;
const GOOGLE = `<meta charset='utf-8'><b style="font-weight:normal;" id="docs-internal-guid-1"><h2 dir="ltr"><span style="font-size:16pt;font-weight:400;">Times</span></h2><p dir="ltr"><span style="font-weight:700;">Every</span><span style="font-weight:400;"> hour, </span><a href="https://example.com/x" style="text-decoration:none;"><span style="text-decoration:underline;">see</span></a></p><ul><li dir="ltr"><p dir="ltr" role="presentation"><span>Coat</span></p></li></ul></b>`;

for (const [from, html, want] of [
  ["Word", WORD, `<h2>Times</h2><p><strong>Every</strong> hour, <a href="https://example.com/x">see</a></p><ul><li>Coat</li><li>Hat</li></ul>`],
  ["Google Docs", GOOGLE, `<h2>Times</h2><p><strong>Every</strong> hour, <a href="https://example.com/x">see</a></p><ul><li>Coat</li></ul>`],
  ["a web page", `<div class="a" style="color:red"><h3>Times</h3><div>Every hour<img src="x" onerror="alert(1)"></div><script>x</script></div><a href="javascript:x()">no</a>`, `<h3>Times</h3><p>Every hour<img src="x"></p><p>no</p>`],
]) {
  test(`a text pasted from ${from} brings only its structure`, async ({ page, cms }) => {
    const path = await cms.page({ body: "<br>" });
    await page.goto(`.${path}`);
    await editor(page).click();
    await paste(page, html);
    await expect(editor(page)).toContainText("Every hour");
    await saveDraft(page);
    expect(await cms.field(path, "body")).toBe(want);
  });
}

test("Escape and Tab lead out of a table and a list, to the buttons of the table and to the next field", async ({ page, cms }) => {
  const path = await cms.page({ body: "<table><tbody><tr><td>A</td><td>B</td></tr><tr><td>C</td><td>D</td></tr></tbody></table><ul><li>One</li><li>Two</li></ul>" });
  await page.goto(`.${path}`);
  await editor(page).getByText("C", { exact: true }).click();
  const hint = page.getByText("Esc, then Tab leaves the text");
  await expect(hint).toHaveCount(0);
  await page.keyboard.press("Tab"); // to the next cell
  await expect(hint).toBeVisible();
  await page.keyboard.press("Escape");
  await page.keyboard.press("Tab");
  await expect(button(page, "Add a row below")).toBeFocused();
  await expect(hint).toHaveCount(0);
  for (let i = 0; i < 2; i++) await page.keyboard.press("Tab");
  await expect(button(page, "Delete this row")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(editor(page).getByRole("row")).toHaveCount(1);

  await editor(page).getByText("Two").click();
  await page.keyboard.press("Escape");
  await page.keyboard.press("Shift+Tab");
  await expect(toolbar(page).locator(":focus")).toHaveCount(1);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toContain("<ul><li>One</li><li>Two</li></ul>");
});

test("Home and End lead to the ends of the toolbar, and Enter from an alt text back to the text", async ({ page, cms }) => {
  const path = await cms.page({ body: `<p>Quay <img src="image:${(await cms.image()).split("/").at(-1)}"></p>` });
  await page.goto(`.${path}`);
  await button(toolbar(page), "Bold").focus();
  await page.keyboard.press("End");
  await expect(toolbar(page).getByRole("button").last()).toBeFocused();
  await page.keyboard.press("Home");
  await expect(button(toolbar(page), "Heading 2")).toBeFocused(); // there is nothing to undo

  await editor(page).locator("p").click({ position: { x: 5, y: 5 } });
  await page.keyboard.press("Control+End");
  await page.keyboard.press("ArrowLeft");
  await page.getByRole("textbox", { name: "Alt text" }).focus();
  await page.keyboard.type("A crane");
  await page.keyboard.press("Enter");
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type(" at five");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toMatch(/^<p>Quay <img src="image:\d+" alt="A crane"> at five<\/p>$/);
});

test("an image of another website has its place in the text", async ({ page, cms }) => {
  const path = await cms.page({ body: "<br>" });
  await page.goto(`.${path}`);
  await editor(page).click();
  await paste(page, `<p>Two<img src="https://example.com/crane.jpg"></p>`);
  await expect.poll(async () => (await editor(page).locator("img[title]").boundingBox())?.width).toBeGreaterThan(50);
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe(`<p>Two<img src="https://example.com/crane.jpg"></p>`);
});

test("the HTML can be edited, and is stored the way it is shown afterwards", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await button(page, "Edit the HTML").click();
  for (const name of ["Bold", "Heading 2", "Bulleted list", "Link"]) await expect(button(page.getByRole("toolbar"), name)).toBeDisabled();
  await editor(page).fill(`<h1 class="x">From source</h1>`);
  for (let i = 0; i < "source</h1>".length; i++) await page.keyboard.press("ArrowLeft");
  await page.keyboard.type("the ");
  await expect(editor(page)).toHaveValue(`<h1 class="x">From the source</h1>`);
  await button(page, "Edit the HTML").click();
  await expect(editor(page).getByRole("heading", { level: 2 })).toHaveText("From the source");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<h2>From the source</h2>");
});

test("whoever opens the HTML with a click writes there, and in the text again after the next one", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).getByText("Text").click();
  await page.keyboard.press("End");
  const html = button(page, "Edit the HTML");
  await html.click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type("<p>A paragraph</p>");
  await html.click();
  await page.keyboard.type(" and more"); // the space once pressed Undo
  await expect(editor(page).getByText("A paragraph")).toBeVisible();
  await expect(editor(page)).toContainText("Text and more");
  await html.press("Enter"); // with the keyboard one stays on the button
  await expect(html).toBeFocused();
  await html.press("Enter");
  await saveDraft(page);
  expect(await cms.field(path, "body")).toBe("<p>Text and more</p><p>A paragraph</p>");
});

test("the bubble at a selected text formats it, and goes when the text loses the focus", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ body: "<p>One two</p>" })}`);
  await editor(page).getByText("One two").dblclick();
  const bubble = page.locator(".rich-text-bubble");
  await bubble.getByRole("button", { name: "Bold" }).click();
  await expect(editor(page).locator("strong")).toHaveCount(1);
  await expect(bubble).toBeInViewport({ ratio: 1 });
  await page.getByRole("textbox", { name: "Title" }).click();
  await expect(bubble).toHaveCount(0);
});

test("on a phone the bubble of a link and a wide table stay in the frame of the text", async ({ page, cms }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const cells = ["Harbour", "Lighthouse", "Breakwater", "Fishmonger", "Shipyard"].map((word) => `<td>${word}</td>`).join("");
  await page.goto(`.${await cms.page({ body: `<p>The ferry leaves always at <a href="page:2">seven</a></p><table><tbody><tr>${cells}</tr></tbody></table>` })}`);
  await editor(page).getByRole("link").click();
  const bubble = page.locator(".rich-text-bubble");
  await expect(bubble).toContainText("page"); // what it is shows up a little later
  const right = (el: Element) => el.getBoundingClientRect().right;
  const edge = await page.locator(".rich-text-frame").evaluate(right);
  await expect.poll(() => bubble.evaluate(right)).toBeLessThan(edge);
  expect(await editor(page).locator("table").evaluate((el) => el.parentElement!.getBoundingClientRect().right)).toBeLessThan(edge);
  await editor(page).getByText("Shipyard").scrollIntoViewIfNeeded();
  await expect(editor(page).getByText("Shipyard")).toBeInViewport({ ratio: 1 });
});

test("a script's action that looks where the caret is follows it", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ body: "<p>Text</p><table><tbody><tr><td>Cell</td></tr></tbody></table>" })}`);
  const cell = editor(page).getByText("Cell");
  await expect(cell).toBeVisible();
  await page.evaluate(() => {
    const when = () => !!getSelection()?.anchorNode?.parentElement?.closest("table");
    (window as any).gotailAdmin.registerRichTextAction({ key: "sort", label: "Sort the table", when, run() {} });
  });
  const menu = button(toolbar(page), "More actions"); // for more than two
  await cell.click();
  await expect(menu).toBeVisible();
  await editor(page).getByText("Text", { exact: true }).click();
  await expect(menu).toHaveCount(0);
});

test("whoever changes or removes a link can write on in its words", async ({ page, cms }) => {
  const body = '<p>See <a href="/x">the timetable</a> for more</p>';
  const path = await cms.page({ body });
  await page.goto(`.${path}`);
  const write = async (button: string, words: string) => {
    await editor(page).locator("a").click();
    await page.getByRole("button", { name: button }).click();
    if (button === "Change link") {
      const dialog = page.getByRole("dialog");
      await dialog.getByLabel("Address", { exact: true }).last().fill("https://example.com");
      await page.keyboard.press("Enter");
      await expect(dialog).toBeHidden();
    }
    await page.keyboard.type(words);
  };
  await write("Change link", "1");
  await write("Remove link", "2");
  await saveDraft(page);
  expect((await cms.field(path, "body")).replace(/[12]/g, "")).toBe("<p>See the timetable for more</p>");
});
