// The time zone in which the admin says when something happens: the one that the account has chosen in its profile, or else
// that of the browser. The fields of a project stay in the zone of the server.

let chosen: string | undefined;

// zone is for Intl, where undefined is the zone of the browser.
export const zone = () => chosen;

export const setZone = (name?: string) => void (chosen = known(name));

// known is undefined for "", and for a name that this browser does not know.
export function known(name?: string): string | undefined {
  try {
    return name && new Intl.DateTimeFormat("en", { timeZone: name }) ? name : undefined;
  } catch {
    return undefined;
  }
}

// wallTime is what a calendar and a clock there show at a moment: "2026-12-28T09:00:00".
export const wallTime = (d: Date) => d.toLocaleString("sv-SE", { timeZone: chosen }).replace(" ", "T");

// momentAt is the opposite: when they show this. As with a Date, of an hour that comes twice in autumn it is the first,
// and a time in the hour that is left out in spring is moved on.
export function momentAt(wall: string): Date {
  const wanted = Date.parse(`${wall}Z`);
  const ahead = (ms: number) => Date.parse(`${wallTime(new Date(ms))}Z`) - ms; // of UTC, at that moment
  const [before, after] = [-86_400_000, 86_400_000].map((day) => wanted - ahead(wanted + day)); // the clocks may change in between
  return new Date(before + ahead(before) !== wanted && after + ahead(after) === wanted ? after : before);
}
