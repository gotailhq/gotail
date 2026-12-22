// The admin extension that ui-smoke.mjs injects into every page before the admin's own
// scripts, so that the checks do not depend on the project's extension.
(function () {
  var attempts = 0;

  function register() {
    var g = window.gotailAdmin;
    if (!g) {
      // The bootstrap has not run yet. Give up in the end, for a page without the admin.
      if (++attempts < 2000) setTimeout(register, 5);
      return;
    }

    // Pages: one action in all three places, for two page types.
    g.registerPageAction({
      key: "fixture.seo",
      label: "SEO check",
      place: ["toolbar", "row", "form"],
      types: ["models.ArticlePage", "models.HomePage"],
      run: function (ctx) {
        ctx.toast("ok", "SEO check ran for " + ctx.pages.length + " page(s) in the " + ctx.place + ".");
      },
    });

    // Only for article pages: another type shows it disabled, with a reason.
    g.registerPageAction({
      key: "fixture.articleOnly",
      label: "Article only",
      place: ["toolbar"],
      types: ["models.ArticlePage"],
      run: function (ctx) {
        ctx.toast("ok", "Article-only action ran for " + ctx.pages.length + " page(s).");
      },
    });

    // Refuses the list and accepts the form, because why is told the place.
    g.registerPageAction({
      key: "fixture.place",
      label: "Where am I",
      place: ["row", "form"],
      why: function (ctx) {
        return ctx.place === "row" ? "Not from the list." : "";
      },
      run: function (ctx) {
        ctx.toast("ok", "Ran from the " + ctx.place + ".");
      },
    });

    // A row action on another list, and one whose reason depends on the row.
    g.registerMediaAction({
      key: "fixture.mediaCheck",
      label: "Check image",
      description: "Look for missing alt text on this image.",
      place: ["row"],
      run: function (ctx) {
        ctx.toast("ok", "Checked " + ctx.media[0].label + ".");
      },
    });

    g.registerMediaAction({
      key: "fixture.mediaAlt",
      label: "Suggest alt text",
      place: ["row"],
      why: function (ctx) {
        return ctx.media[0].label ? "This image already has a title." : "";
      },
      run: function (ctx) {
        ctx.toast("ok", "Suggested alt text.");
      },
    });

    // Five row actions are offered in all, too many for buttons, so they become a menu.
    g.registerMediaAction({
      key: "fixture.mediaMeta",
      label: "Show metadata",
      place: ["row"],
      run: function (ctx) {
        ctx.toast("ok", "Metadata for " + ctx.media[0].label + ".");
      },
    });

    g.registerDocumentAction({
      key: "fixture.docWords",
      label: "Word count",
      description: "Count the words in this document.",
      place: ["row"],
      when: function (ctx) {
        return !!ctx.documents[0].label;
      },
      run: function (ctx) {
        ctx.toast("ok", "Counted " + ctx.documents[0].label + ".");
      },
    });

    g.registerMediaAction({
      key: "fixture.mediaReview",
      label: "Send for review",
      description: "Ask an editor to look at this image.",
      place: ["row"],
      run: function (ctx) {
        ctx.toast("ok", "Sent " + ctx.media[0].label + " for review.");
      },
    });

    g.registerMediaAction({
      key: "fixture.mediaRename",
      label: "Rename file",
      description: "Rename the stored file, keeping its url.",
      place: ["row"],
      run: function (ctx) {
        ctx.toast("ok", "Renamed " + ctx.media[0].label + ".");
      },
    });

    g.registerMediaAction({
      key: "fixture.mediaHidden",
      label: "Never offered",
      place: ["row"],
      when: function () {
        return false;
      },
      run: function (ctx) {
        ctx.toast("error", "This must never run.");
      },
    });

    // Two form actions: one asks first, the other reads a value being edited.
    g.registerSiteAction({
      key: "fixture.siteAudit",
      label: "Audit site",
      place: ["form"],
      confirm: function () {
        return "Audit the settings of this site?";
      },
      confirmLabel: "Run the audit",
      run: function (ctx) {
        ctx.toast("ok", "Audited " + ctx.sites[0].label + ".");
      },
    });

    g.registerSiteAction({
      key: "fixture.siteHost",
      label: "Ping host",
      description: "Ask the site's own host whether it answers.",
      place: ["form"],
      why: function (ctx) {
        var values = ctx.data || {};
        return (values.hostname || "").trim() ? "" : "Set a hostname first.";
      },
      run: function (ctx) {
        ctx.toast("ok", "Pinged " + (ctx.data || {}).hostname + ".");
      },
    });

    g.registerSlot("page.header", function (el, ctx) {
      el.setAttribute("data-ext-slot", "page.header");
      el.textContent = "extension header for page " + ctx.pageId;
    });

    g.registerSlot("dashboard.afterStats", function (el) {
      el.setAttribute("data-ext-slot", "dashboard.afterStats");
      el.textContent = "extension dashboard section";
    });

    // Every lifecycle event, recorded where the smoke test can read it back.
    window.__gotailExtEvents = [];
    g.on("screen", function (ctx) {
      window.__gotailExtEvents.push("screen:" + ctx.path);
    });
    g.on("save", function (ctx) {
      window.__gotailExtEvents.push("save:" + ctx.type);
    });
    g.on("signIn", function (ctx) {
      window.__gotailExtEvents.push("signIn:" + (ctx.user && ctx.user.email));
    });

    window.__gotailExtReady = true;
  }

  register();
})();
