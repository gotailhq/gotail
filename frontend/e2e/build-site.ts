// Builds the test site of internal/uitest once per run. It embeds frontend/dist, so run
// "npm run build" first after a change to the admin.
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export default function buildSite() {
  const dir = mkdtempSync(join(tmpdir(), "gotail-e2e-"));
  process.env.GOTAIL_SITE = join(dir, "site.exe");
  // -w leaves out debug data, which some Windows machines refuse to load.
  execFileSync("go", ["build", "-ldflags=-w", "-o", process.env.GOTAIL_SITE, "./internal/uitest"], {
    cwd: resolve(import.meta.dirname, "../.."),
    stdio: "inherit",
  });
  return () => rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
}
