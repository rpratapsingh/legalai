import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import type { Plugin } from "vite";
import { defineConfig } from "vitest/config";

const OFFICE = '<script src="https://appsforoffice.microsoft.com/lib/1/hosted/office.js"></script>';
// Word requires its script to come from Microsoft. Nothing else may, and the page can
// send what it knows only to our own address.
const POLICY = "default-src 'self'; script-src 'self' https://appsforoffice.microsoft.com; connect-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'";

/** In a build: the content policy. On a developer's computer: a stand-in for Word, unless WORD=real. */
const word = (): Plugin => ({
  name: "word",
  transformIndexHtml: {
    order: "pre",
    handler(html, { server }) {
      if (!html.includes(OFFICE)) throw new Error("the page must load Word's script");
      if (!server) return html.replace("<head>", `<head><meta http-equiv="Content-Security-Policy" content="${POLICY}" />`);
      return process.env.WORD === "real" ? html : html.replace(OFFICE, '<script type="module" src="/src/standin-page.ts"></script>');
    },
  },
});

export default defineConfig({
  base: "/word-addin/",
  plugins: [react(), tailwindcss(), word()],
  build: { rolldownOptions: { input: ["index.html", "dialog.html"] } },
  server: { host: "127.0.0.1", port: 5174, strictPort: true, hmr: { clientPort: 5174 } },
  test: { environment: "jsdom" },
});
