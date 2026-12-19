import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const backend = env.VITE_BACKEND_URL || "http://127.0.0.1:8080";
  const backendOrigin = new URL(backend).origin;
  const proxy = {
    target: backend,
    changeOrigin: true,
    configure: (proxy: {
      on: (
        event: string,
        handler: (
          proxyReq: { setHeader: (name: string, value: string) => void },
          req: { headers: Record<string, string | string[] | undefined> },
        ) => void,
      ) => void,
    }) => {
      // The backend applies its origin check to mutating requests. In dev the
      // browser talks to Vite, so rewrite the dev origin to the backend origin
      // after Vite's same-origin proxy has already accepted the request.
      proxy.on("proxyReq", (proxyReq, req) => {
        if (req.headers.origin) proxyReq.setHeader("origin", backendOrigin);
      });
    },
  };
  return {
    plugins: [react()],
    base: "/",
    build: {
      outDir: "../internal/ui/dist",
      emptyOutDir: true,
      assetsDir: "assets",
      sourcemap: false,
    },
    server: {
      host: "127.0.0.1",
      port: 5173,
      strictPort: true,
      proxy: {
        "/api": proxy,
        "/login": proxy,
      },
    },
  };
});
