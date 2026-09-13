// Brand assets, all derived from `assets/gotail-logo.webp` (the source artwork):
//   assets/gotail-logo.png — full logo (mark + wordmark), background keyed out
//   assets/gotail-mark.png — artwork only, background keyed out
// Regenerate the derived files with `.build/shots/derive-logo.mjs`.

import logoUrl from "./assets/gotail-logo.png";
import markUrl from "./assets/gotail-mark.png";

export const logo = logoUrl;
export const mark = markUrl;
