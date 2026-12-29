import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./translated";
import "./index.css";
import "./tiptap/editor.css";
import { App } from "./app";
import { loadEditor } from "./blocks/richtext";
import { load } from "./lazy-controls";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>
);

// Now, because the next deploy takes these files away from a tab that stays open.
setTimeout(() => {
  for (const part of [load, loadEditor]) part().catch(() => undefined);
}, 1000);
