// The addresses that a link can have. The site leaves out all others, see core/richtext/policy.go.

export const REFERENCE = /^(page|document|image):(\d+)/;

// encoded is for spaces and lone percent signs: with one of them the site would leave the link out.
export const encoded = (url: string) => url.trim().replace(/\s/g, "%20").replace(/%(?![0-9a-f]{2})/gi, "%25");

// complete adds the https:// or mailto: that was not typed. A name can have letters of any language, with signs above and below them.
export function complete(typed: string): string {
  const url = encoded(typed);
  if (/^[^/@]+@[^/@]+$/.test(url) && !url.includes(":")) return `mailto:${url}`;
  return /^[\p{L}\p{M}\p{N}_-]+(\.[\p{L}\p{M}\p{N}_-]+)+([/?#:]|$)/u.test(url) ? `https://${url}` : url;
}

// wrongWith says why visitors would not get this link.
export function wrongWith(href: string): string {
  const kind = /^([a-z][a-z0-9+.-]*):/i.exec(href)?.[1].toLowerCase();
  if (kind && !REFERENCE.test(href) && !["http", "https", "mailto", "tel"].includes(kind)) return `“${kind}:” does not work here. An address can begin with https://, http://, mailto: or tel:.`;
  return URL.canParse(href, location.href) ? "" : "This address is not complete.";
}
