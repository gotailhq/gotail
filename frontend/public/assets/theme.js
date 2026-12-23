// Runs before the first paint, so that a dark admin does not flash white.
(() => {
  const system = matchMedia("(prefers-color-scheme: dark)");
  const apply = () => {
    const choice = localStorage.getItem("gotail.theme");
    document.documentElement.dataset.theme = choice === "dark" || (choice === "system" && system.matches) ? "dark" : "light";
  };
  apply();
  system.addEventListener("change", apply);
  addEventListener("storage", apply); // chosen in another tab
  addEventListener("gotail:theme", apply);
})();
