import { createLogger, defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

// Signed storage URLs and WebSocket tokens belong to the request, never its logs.
function redactRequestQuery(message: string): string {
  return message.replace(
    /((?:http proxy error|Malformed URI sequence in request URL):\s*)([^\s\u001b]+)/g,
    (_match, prefix: string, url: string) => prefix + url.split(/[?#]/, 1)[0],
  );
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "PONCIS_");
  const target = env.PONCIS_BACKEND_URL || "http://127.0.0.1:8080";
  const origin = env.PONCIS_PUBLIC_URL || "http://localhost:8080";
  const logger = createLogger();
  const error = logger.error.bind(logger), warn = logger.warn.bind(logger);
  logger.error = (message, options) => error(redactRequestQuery(message), options);
  logger.warn = (message, options) => warn(redactRequestQuery(message), options);
  return {
    customLogger: logger,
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
