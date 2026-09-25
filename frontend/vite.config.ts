import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// The SPA is served under /admin/ by the Go binary (the compiled bundle is
// embedded via go:embed), so all asset URLs are rooted there.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  base: "/admin/",
  experimental: {
    // An asset referenced from JavaScript or CSS is emitted relative to the
    // module that asks for it, so it inherits the build id the entry carries
    // (…/assets/<id>/index.js -> …/assets/<id>/gotail-logo.webp) and can be
    // cached as immutably as the code around it. index.html keeps absolute
    // paths: that is the one file the server rewrites with the id (see web.go).
    renderBuiltUrl: (_filename, { hostType }) =>
      hostType === "js" || hostType === "css" ? { relative: true } : undefined,
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        // Stable file names, one rule for the whole folder: no content hashes.
        //
        // The bundle is committed — it is what `go build` embeds — and a hash in
        // the name turns every UI change into one deleted file plus one added one
        // in git: no path to follow through history, and nothing to review. The
        // stable names do not cost caching, because the *URL* is versioned
        // instead: the server puts a digest of the bundle in the asset paths of
        // index.html, and everything under …/assets/<id>/ is served immutable
        // (see serveSPA in web.go).
        //
        // No manualChunks, and no chunk per screen either: screens are a few kB
        // each, so splitting them saved ~54 kB gzipped on a cold load while
        // adding a request the first time one is opened (see router.tsx). The
        // one thing worth deferring is a heavy control, and that is done where it
        // is used rather than here.
        //
        // A name to avoid if a lazy route ever comes back: two modules in this
        // project are called index (the entry, and src/blocks/index.ts), and a
        // shared chunk Rollup calls "index" would come out as index2.js.
        entryFileNames: "assets/[name].js",
        chunkFileNames: "assets/[name].js",
        assetFileNames: "assets/[name][extname]",
      },
    },
  },
});
