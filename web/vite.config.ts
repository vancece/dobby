import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import fs from 'node:fs';
import path from 'node:path';

const dataDir = process.env.DOBBY_DATA_DIR || './data';
const tokenFile = path.resolve(dataDir, 'gateway.token');
const target = process.env.DOBBY_GATEWAY || 'http://127.0.0.1:18745';

// The browser never sees the bearer token: the dev proxy injects it from the
// token file on every request, and re-reads it so agentd restarts are seamless.
export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    proxy: {
      '/v1': {
        target,
        changeOrigin: true,
        configure(proxy) {
          proxy.on('proxyReq', (req) => {
            try {
              req.setHeader('Authorization', `Bearer ${fs.readFileSync(tokenFile, 'utf8').trim()}`);
            } catch {
              // agentd not running yet; the request will surface a clear error.
            }
          });
        },
      },
    },
  },
});
