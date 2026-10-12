import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const target = env.PONCIS_BACKEND_URL || "http://127.0.0.1:8080";
  const origin = env.PONCIS_PUBLIC_URL || "http://localhost:8080";
  return {
    plugins: [react()],
    server: {
      port: 5173,
      strictPort: true,
      // Windows edits on a WSL-mounted workspace do not reliably emit inotify events.
      watch:
        process.platform === "linux" && process.cwd().startsWith("/mnt/")
          ? { usePolling: true, interval: 300 }
          : undefined,
      proxy: {
        "/api": { target, changeOrigin: true, headers: { Origin: origin } },
        "/ws": {
          target,
          changeOrigin: true,
          ws: true,
          headers: { Origin: origin },
        },
      },
    },
    test: {
      environment: "jsdom",
      setupFiles: ["./src/test/setup.ts"],
      clearMocks: true,
    },
  };
});
