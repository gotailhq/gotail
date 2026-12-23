import logoUrl from "./assets/gotail-logo.svg";
import markUrl from "./assets/gotail-mark.svg?inline"; // a file would come later than the rest

// Config.AdminName and Config.AdminLogo of the project, if it has them.
const own = document.querySelector<HTMLMetaElement>('meta[name="gotail-brand"]');

export const name = own?.content || "GoTail";
export const mark = own?.dataset.logo || markUrl;
// GoTail's logo with its name in it. A project's own logo is shown next to the name.
export const logo = own?.content || own?.dataset.logo ? undefined : logoUrl;
export const tabTitle = own?.content || "GoTail admin";
