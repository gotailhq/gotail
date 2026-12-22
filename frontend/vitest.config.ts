import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// Ahead of UTC, where a day cut at UTC midnight is the wrong day.
process.env.TZ = "Europe/Kiev";

export default defineConfig({
  plugins: [react()],
  test: {
    environment: "jsdom",
    environmentOptions: { jsdom: { url: "http://gotail.test/admin/" } },
    setupFiles: ["./test/setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    css: false,
    env: { DEBUG_PRINT_LIMIT: "2000" },
    // A whole screen is slow to draw when every core is busy.
    testTimeout: 30_000,
  },
});
