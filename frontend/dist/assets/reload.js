// A reload shows the picture from before until the admin has drawn its first screen, so that nothing flickers.
(() => {
  const root = document.getElementById("root");
  const kept = JSON.parse(sessionStorage.getItem("gotail.picture"));
  sessionStorage.removeItem("gotail.picture");
  if (kept?.url === location.href && performance.getEntriesByType("navigation")[0]?.type === "reload") {
    const picture = Object.assign(document.createElement("div"), { id: "picture", inert: true, innerHTML: kept.html });
    const end = () => {
      watch.disconnect();
      picture.remove();
    };
    const watch = new MutationObserver(() => root.offsetHeight > 0 && end());
    watch.observe(root, { childList: true, subtree: true });
    setTimeout(end, 5000); // if the admin does not come
    root.before(picture);
    document.title = kept.title;
  }
  addEventListener("pagehide", () => {
    if (!document.getElementById("admin-main")) return; // the sign-in screen
    const copy = document.implementation.createHTMLDocument().importNode(root, true); // where images are not loaded again
    for (const input of copy.querySelectorAll("[type=password]")) input.removeAttribute("value");
    for (const frame of copy.querySelectorAll("iframe")) frame.removeAttribute("src"); // it loads again soon enough
    try {
      sessionStorage.setItem("gotail.picture", JSON.stringify({ url: location.href, title: document.title, html: copy.innerHTML }));
    } catch {
      // It is too large, so the next reload flickers.
    }
  });
})();
