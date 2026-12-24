import { defineConfig } from "@playwright/test";
import type { SiteOptions } from "./e2e/site";

const patience = process.env.CI ? 3 : 1; // the machines of GitHub have two processors

export default defineConfig<object, SiteOptions>({
  testDir: "e2e",
  outputDir: ".tmp/playwright",
  globalSetup: "./e2e/build-site.ts",
  fullyParallel: true,
  workers: patience > 1 ? 2 : 4,
  timeout: 30_000 * patience,
  expect: { timeout: 5_000 * patience },
  forbidOnly: !!process.env.CI,
  reporter: "list",
  use: {
    channel: "chrome",
    viewport: { width: 1280, height: 1000 },
    actionTimeout: 10_000 * patience,
    trace: "retain-on-failure",
  },
});
