import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  // Opened through the gateway on 8080; live reload connects here directly.
  server: { host: "127.0.0.1", port: 5173, strictPort: true, hmr: { clientPort: 5173 } },
  test: { environment: "jsdom" },
});
