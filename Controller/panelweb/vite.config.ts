import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwind from "@tailwindcss/vite";
import type { ProxyOptions } from "vite";

const apiTarget = process.env.OPENICE_DEV_API || "http://127.0.0.1:18820";
const debugAPI = process.env.OPENICE_DEV_DEBUG !== "0";
const apiProxy: ProxyOptions = {
  target: apiTarget,
  changeOrigin: true,
  configure(proxy) {
    proxy.on("proxyReq", request => request.setHeader("Origin", apiTarget));
  },
};

export default defineConfig({
  base: "./",
  resolve: { alias: { "@": new URL("./src", import.meta.url).pathname.replace(/^\/(?=[A-Za-z]:)/, "").split("/").map(decodeURIComponent).join("/") } },
  plugins: [react(), tailwind()],
  server: { host: "127.0.0.1", proxy: { "/api": apiProxy } },
  define: { "import.meta.env.VITE_OPENICE_DEBUG_API": JSON.stringify(debugAPI) },
  build: { target: "es2020" },
});
