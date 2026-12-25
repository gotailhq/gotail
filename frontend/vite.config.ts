import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The Go binary serves the admin under /admin/.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  base: "/admin/",
  experimental: {
    // Relative URLs inherit the build id that internal/spa puts in the entry's path, so they can
    // be cached forever. index.html keeps absolute paths, which internal/spa rewrites.
    renderBuiltUrl: (_filename, { hostType }) =>
      hostType === "js" || hostType === "css" ? { relative: true } : undefined,
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    license: { fileName: "licenses.md" },
    rolldownOptions: {
      output: {
        // No content hashes: dist is committed, and a hash would turn every change into a
        // deleted and an added file. internal/spa versions the URLs instead.
        entryFileNames: "assets/[name].js",
        chunkFileNames: "assets/[name].js",
        assetFileNames: "assets/[name][extname]",
      },
    },
  },
});
