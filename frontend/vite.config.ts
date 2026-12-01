import { defineConfig } from "vite";
import vue from "@vitejs/plugin-vue";

// Wails 通过内嵌 FS 提供静态资源，因此 base 必须是相对路径，
// 否则打包后 index.html 里的 /assets/... 会指向不存在的根路径。
export default defineConfig({
  base: "./",
  plugins: [vue()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "chrome110",
    chunkSizeWarningLimit: 1500,
  },
  server: {
    port: 34115,
    strictPort: true,
  },
});
