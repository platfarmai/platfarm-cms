import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// Served behind the gateway at /api/cms/console/ (see plugin.yaml admin_ui).
export default defineConfig({
  base: "/api/cms/console/",
  plugins: [vue()],
  build: { outDir: "dist", emptyOutDir: true },
});
