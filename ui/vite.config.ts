import { fileURLToPath, URL } from "node:url";

import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// The SPA is served by nginx (ui/Dockerfile), which proxies the
// API to the backend pod. Dev proxies the same paths to a local `warrant serve`
// on :8080, so the browser talks to one origin either way and the session
// cookie behaves the same.
//
// Two paths only: warrant has no webhook and nothing an external
// system reaches — every route but the SPA itself sits behind Keycloak.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
  },
  build: { outDir: "dist", emptyOutDir: true },
  server: {
    proxy: {
      "/api": "http://localhost:8080",
      "/auth": "http://localhost:8080",
    },
  },
});
