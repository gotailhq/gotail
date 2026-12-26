// Registered by internal/uitest. A plain text area edits long text, and the dashboard shows
// what the script was told.
gotailAdmin.ready(function (extras) {
  var signedIn = "";
  gotailAdmin.on("signIn", function (ctx) { signedIn = ctx.user.email; });
  gotailAdmin.registerFieldEditor("textarea", {
    render: function (el, ctx) {
      var area = document.createElement("textarea");
      area.className = "plain-editor";
      area.setAttribute("aria-label", ctx.view.label);
      area.value = ctx.value;
      area.oninput = function () { ctx.onChange(area.value); };
      el.appendChild(area);
    },
  });
  // One of these two is there: the first without, the second with a selected text.
  gotailAdmin.registerRichTextAction({
    key: "sign",
    label: "Add a signature",
    when: function (ctx) { return ctx.richText.selection === ""; },
    run: function (ctx) { ctx.richText.insert("<p>Yours, Tom &amp; Jerry</p>"); },
  });
  gotailAdmin.registerRichTextAction({
    key: "shout",
    label: "Shout",
    when: function (ctx) { return ctx.richText.selection !== ""; },
    run: function (ctx) { ctx.richText.insert(ctx.richText.selection.toUpperCase()); },
  });
  gotailAdmin.registerRichTextAction({
    key: "quote",
    label: "Bracket",
    confirm: function () { return "Put it in brackets?"; },
    run: function (ctx) { ctx.richText.insert("[" + ctx.richText.selection + "]"); },
  });
  gotailAdmin.registerRichTextAction({
    key: "finish",
    label: "Finish",
    why: function (ctx) { return ctx.richText.html.indexOf("AB") < 0 ? "" : "It is finished already."; },
    run: function (ctx) {
      ctx.richText.insert("A");
      ctx.richText.insert("B");
      return ctx.save();
    },
  });
  gotailAdmin.registerSnippetAction({
    key: "greet",
    label: "Greet",
    place: ["row", "form"],
    types: ["authors"],
    confirm: function (ctx) { return "Greet " + ctx.snippets[0].label + "?"; },
    run: function (ctx) { ctx.toast("ok", "Hello " + ctx.snippets[0].label); },
  });
  gotailAdmin.registerUserAction({ key: "badge", label: "Print a badge", place: "form", run: function () {} });
  gotailAdmin.registerRedirectAction({ key: "try", label: "Try it", place: "form", run: function () {} });
  gotailAdmin.registerBlockAction({
    key: "describe",
    label: "Describe",
    types: ["char"],
    applies: function (block) { return block.value.value !== "secret"; },
    run: function (ctx) { ctx.toast("ok", [ctx.pages[0].type, ctx.data.headline, ctx.blocks[0].value.value].join(" / ")); },
  });
  gotailAdmin.registerDashboardCard({ title: "Broken", render: function () { throw new Error("broken on purpose"); } });
  gotailAdmin.registerDashboardCard({
    title: "Works",
    render: function (el) {
      el.textContent = [extras.hasPerm("page:view"), signedIn].join(" ");
    },
  });
});
