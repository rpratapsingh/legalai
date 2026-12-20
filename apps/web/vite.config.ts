import { createReadStream, readdirSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { basename, dirname, join } from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";

/** Serves the files pdf.js needs for scans and unusual fonts from our own address,
 *  under /pdfjs. Left out: the script engine, because we never run a file's
 *  scripts, and the Liberation fonts, because they are under the GPL. */
function pdfFiles(): Plugin {
  const home = dirname(createRequire(import.meta.url).resolve("pdfjs-dist/package.json"));
  const files = new Map<string, string>(["wasm", "cmaps", "iccs", "standard_fonts"].flatMap((d) => readdirSync(join(home, d)).filter((f) => !/quickjs|liberation/i.test(f)).map((f) => [`pdfjs/${d}/${f}`, join(home, d, f)] as const)));
  return {
    name: "pdf-files",
    configureServer: (s) => void s.middlewares.use((q, r, next) => {
      const from = files.get((q.url ?? "").split("?")[0]!.slice(1));
      if (!from) return next();
      r.setHeader("Content-Type", from.endsWith(".wasm") ? "application/wasm" : basename(from).endsWith(".js") ? "text/javascript" : "application/octet-stream");
      createReadStream(from).pipe(r);
    }),
    generateBundle() { for (const [fileName, from] of files) this.emitFile({ type: "asset", fileName, source: readFileSync(from) }); },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), pdfFiles()],
  // Opened through the gateway on 8080; live reload connects here directly.
  server: { host: "127.0.0.1", port: 5173, strictPort: true, hmr: { clientPort: 5173 } },
  test: { environment: "jsdom" },
});
