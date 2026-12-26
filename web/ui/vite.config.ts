import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// Build output lands in web/ui/dist and is embedded into the Go binary.
// Dev server proxies API paths to the Go backend; override the target with
// VITE_API_TARGET (e.g. VITE_API_TARGET=http://127.0.0.1:9090 npm run dev).
const API_PATHS = [
  '/api',
  '/auth',
  '/admin',
  '/mailbox',
  '/get_status',
  '/start_check',
  '/stop_check',
  '/get_valid_text',
  '/jobs',
  '/healthz',
];

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '.', '');
  const target = env.VITE_API_TARGET || 'http://127.0.0.1:8080';
  const proxy: Record<string, string> = {};
  for (const path of API_PATHS) proxy[path] = target;

  return {
    plugins: [react(), tailwindcss()],
    build: {
      outDir: 'dist',
      emptyOutDir: true,
    },
    server: {
      port: 5173,
      proxy,
    },
  };
});
