import { editor, expect, parts, test } from "./site";

test("a script can register everything inside ready", async ({ page, cms }) => {
  await page.goto("./");
  await expect(page.getByText("true admin@example.com")).toBeVisible();
  await page.goto(`.${await cms.page()}`);
  await expect(page.getByRole("button", { name: "Add a signature" })).toBeVisible();
});

test("a script's field editor starts with the value", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ notes: "Keep me" })}`);
  await expect(page.getByRole("tabpanel", { name: "Content" }).locator(".plain-editor")).toHaveValue("Keep me");
});

test("a script can change the selected text and save it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await editor(page).getByText("Text").selectText();
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "body")).toBe("<p>AB</p>");
});

test("a script can change the source and save it", async ({ page, cms }) => {
  const path = await cms.page();
  await page.goto(`.${path}`);
  await page.getByRole("button", { name: "Edit the HTML" }).click();
  await page.getByRole("button", { name: "Finish" }).click();
  await expect(page.getByText("Draft saved")).toBeVisible();
  expect(await cms.field(path, "body")).toBe("<p>Text</p>AB");
});

test("the buttons of a script follow the selection and the text", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ body: "<p>One two</p>" })}`);
  const [sign, shout, finish] = ["Add a signature", "Shout", "Finish"].map((name) => page.getByRole("button", { name }));
  await editor(page).click();
  await expect(sign).toBeVisible();
  await page.keyboard.press("Control+End");
  await page.keyboard.press("Shift+ArrowLeft");
  await expect(shout).toBeVisible();
  await expect(sign).toBeHidden();
  await page.keyboard.press("Shift+ArrowRight");
  await expect(sign).toBeVisible();
  await expect(shout).toBeHidden();
  await editor(page).getByText("One two").dblclick({ position: { x: 8, y: 8 } });
  await shout.click();
  await expect(editor(page)).toHaveText("ONE two");
  await sign.click();
  await expect(editor(page).locator("p")).toHaveText(["ONE", "Yours, Tom & Jerry", "two"]);
  await expect(finish).toBeEnabled();
  await page.keyboard.type("AB");
  await expect(finish).toBeDisabled();
  await page.keyboard.press("Backspace");
  await expect(finish).toBeEnabled();
});

test("many actions of scripts are a menu, which keeps the selection", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await editor(page).getByText("Text").selectText();
  await page.evaluate(() =>
    (window as any).gotailAdmin.registerRichTextAction({
      key: "exclaim",
      label: "Exclaim",
      run: async ({ richText }: any) => richText.insert(`<b>${richText.selection}!</b>`),
    })
  );
  await page.getByRole("toolbar").getByRole("button", { name: "More actions" }).click();
  await page.getByRole("menuitem", { name: "Exclaim" }).click();
  await expect(editor(page).locator("strong")).toHaveText("Text!");
  await expect(editor(page)).toBeFocused();
  await page.keyboard.type(" And more");
  await expect(editor(page)).toHaveText("Text! And more");
});

for (const width of [360, 700]) {
  test(`the actions of a script are there on a screen of ${width} pixels, also in a block`, async ({ page, cms }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`.${await cms.page({ parts: parts({ type: "rich_text", value: "<p>In a block</p>" }) })}`);
    const text = page.getByRole("textbox").filter({ hasText: "In a block" });
    await text.getByText("In a block").selectText();
    await page.locator(".rich-text-frame").filter({ has: text }).getByRole("button", { name: "Shout" }).click();
    await expect(text).toHaveText("IN A BLOCK");
  });
}

test("a script action that asks first keeps the selection", async ({ page, cms }) => {
  await page.goto(`.${await cms.page()}`);
  await editor(page).getByText("Text").selectText();
  await page.getByRole("button", { name: "Bracket" }).click();
  const question = page.getByRole("alertdialog");
  await question.getByText("Put it in brackets?").click();
  await question.getByRole("button", { name: "Bracket" }).click();
  await expect(editor(page)).toHaveText("[Text]");
});

test("a script's row action asks before it runs", async ({ page, cms }) => {
  await cms.snippet("authors", { Name: "Zoe" });
  await page.goto("./snippets/authors?q=Zoe");
  await page.getByRole("row", { name: "Zoe" }).getByRole("button", { name: "Greet" }).click();
  const question = page.getByRole("alertdialog");
  await expect(question).toContainText("Greet Zoe?");
  await expect(page.getByText("Hello Zoe")).toBeHidden();
  await question.getByRole("button", { name: "Greet" }).click();
  await expect(page.getByText("Hello Zoe")).toBeVisible();
});

test("script actions show in every form they are registered for", async ({ page, cms }) => {
  const { user } = await cms.send("GET", "/me");
  for (const [path, action] of [
    [await cms.snippet("authors", { Name: "Max" }), "Greet"],
    [`/users/${user.id}`, "Print a badge"],
    ["/settings/redirects/new", "Try it"],
  ]) {
    await page.goto(`.${path}`);
    await expect(page.locator(".action-bar").getByRole("button", { name: action })).toBeVisible();
  }
});

test("a script's block action knows the page and the form", async ({ page, cms }) => {
  await page.goto(`.${await cms.page({ parts: parts({ type: "char", value: "shown" }, { type: "char", value: "secret" }) })}`);
  const describe = page.getByRole("button", { name: "Describe" });
  await expect(describe).toHaveCount(1);
  await page.getByLabel("Headline").fill("Unsaved");
  await describe.click();
  await expect(page.getByText("models.Article / Unsaved / shown")).toBeVisible();
  const texts = page.getByRole("textbox", { name: "Short text" });
  await texts.first().fill("secret");
  await expect(describe).toHaveCount(0);
  await texts.last().fill("open");
  await describe.click();
  await expect(page.getByText("models.Article / Unsaved / open")).toBeVisible();
});
