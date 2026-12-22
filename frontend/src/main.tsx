import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./index.css";
import { App } from "./app";
import { load } from "./lazy-controls";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>
);

// Now, because the next deploy takes the file away from a tab that stays open.
setTimeout(() => load().catch(() => undefined), 1000);
