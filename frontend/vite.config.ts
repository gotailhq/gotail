import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The SPA is served under /admin/ by the Go binary (the compiled bundle is
// embedded via go:embed), so all asset URLs are rooted there.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  base: "/admin/",
  build: { outDir: "dist", emptyOutDir: true },
});
