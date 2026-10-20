// @vitest-environment node
import { createServer as createHttpServer } from "node:http";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createServer, type ViteDevServer } from "vite";
import { afterEach, expect, it, vi } from "vitest";

const servers: ViteDevServer[] = [];
const directories: string[] = [];
afterEach(async () => {
  await Promise.all(servers.splice(0).map(server => server.close()));
  await Promise.all(directories.splice(0).map(directory => rm(directory, { recursive: true, force: true })));
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

async function startProxy(target: string) {
  vi.stubEnv("PONCIS_BACKEND_URL", target);
  const cacheDir = await mkdtemp(join(tmpdir(), "poncis-vite-log-"));
  directories.push(cacheDir);
  const server = await createServer({
    configFile: join(process.cwd(), "vite.config.ts"),
    cacheDir,
    optimizeDeps: { noDiscovery: true, include: [] },
    server: { host: "127.0.0.1", port: 0, strictPort: false, watch: { ignored: ["**/*"] } },
  });
  servers.push(server);
  await server.listen();
  const address = server.httpServer!.address();
  if (!address || typeof address === "string") throw new Error("Expected a TCP proxy listener");
  return `http://127.0.0.1:${address.port}`;
}

async function listen(server: ReturnType<typeof createHttpServer>) {
  await new Promise<void>(resolve => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Expected a TCP upstream listener");
  return `http://127.0.0.1:${address.port}`;
}

const requestPath = "/api/storage/read?path=private%2Fsynthetic.png&expires=123456&signature=synthetic-secret-signature";

it("keeps a failed proxy's path and error while excluding signed query data from logs", async () => {
  const upstream = createHttpServer();
  const target = await listen(upstream);
  await new Promise<void>((resolve, reject) => upstream.close(error => error ? reject(error) : resolve()));
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  const proxy = await startProxy(target);
  const response = await fetch(proxy + requestPath);
  await response.text();
  expect(response.status).toBe(502);
  const logged = errors.mock.calls.flat().join("\n");
  expect(logged).toContain("http proxy error: /api/storage/read");
  expect(logged).toContain("ECONNREFUSED");
  for (const secret of ["signature=", "synthetic-secret-signature", "expires=", "private%2Fsynthetic.png"])
    expect(logged).not.toContain(secret);
});

it("forwards the unchanged signed query to a healthy upstream", async () => {
  let forwarded = "";
  const upstream = createHttpServer((request, response) => {
    forwarded = request.url || "";
    response.writeHead(200).end("ok");
  });
  try {
    const proxy = await startProxy(await listen(upstream));
    const response = await fetch(proxy + requestPath);
    expect(await response.text()).toBe("ok");
    expect(forwarded).toBe(requestPath);
  } finally {
    await new Promise<void>((resolve, reject) => upstream.close(error => error ? reject(error) : resolve()));
  }
});

it("does not persist query tokens in Vite's malformed request warning", async () => {
  const warnings = vi.spyOn(console, "warn").mockImplementation(() => {});
  const proxy = await startProxy("http://127.0.0.1:1");
  const response = await fetch(proxy + "/%E0%AA?token=synthetic-warning-token");
  await response.text();
  const logged = warnings.mock.calls.flat().join("\n");
  expect(logged).toContain("Malformed URI sequence in request URL: /%E0%AA");
  expect(logged).not.toContain("token=");
  expect(logged).not.toContain("synthetic-warning-token");
});
