// Registered by internal/uitest. A plain text area edits long text, and the dashboard shows
// what the script was told.
gotailAdmin.ready(function (extras) {
  var signedIn = "";
  gotailAdmin.on("signIn", function (ctx) { signedIn = ctx.user.email; });
  gotailAdmin.registerFieldEditor("textarea", {
    render: function (el, ctx) {
      var area = document.createElement("textarea");
      area.className = "plain-editor";
      area.value = ctx.value;
      area.oninput = function () { ctx.onChange(area.value); };
      el.appendChild(area);
    },
  });
  gotailAdmin.registerRichTextAction({ key: "sign", label: "Add a signature", run: function (ctx) { ctx.richText.insert("Yours"); } });
  gotailAdmin.registerDashboardCard({ title: "Broken", render: function () { throw new Error("broken on purpose"); } });
  gotailAdmin.registerDashboardCard({
    title: "Works",
    render: function (el) {
      el.className = "works";
      el.textContent = [extras.hasPerm("page:view"), signedIn].join(" ");
    },
  });
});
