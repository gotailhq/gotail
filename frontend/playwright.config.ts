import { defineConfig } from "@playwright/test";
import type { SiteOptions } from "./e2e/site";

export default defineConfig<object, SiteOptions>({
  testDir: "e2e",
  outputDir: ".tmp/playwright",
  globalSetup: "./e2e/build-site.ts",
  fullyParallel: true,
  workers: 4,
  forbidOnly: !!process.env.CI,
  reporter: "list",
  use: {
    channel: "chrome",
    viewport: { width: 1280, height: 1000 },
    actionTimeout: 10_000,
    trace: "retain-on-failure",
  },
});
