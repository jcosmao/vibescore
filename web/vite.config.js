import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { execSync } from 'node:child_process'

// Build stamp (git hash + time), shown in the console and the create bar so a
// stale cached bundle is immediately identifiable.
let stamp = process.env.BUILD_STAMP || 'dev'
try { stamp = execSync('git rev-parse --short HEAD').toString().trim() + ' ' + new Date().toISOString().slice(0, 16) } catch { /* no git (docker): BUILD_STAMP or 'dev' */ }

// In dev, proxy /api to the Go server (run with --dev). In prod, `vite build`
// emits to dist/, which the Go binary embeds and serves.
export default defineConfig({
  plugins: [vue()],
  define: { __BUILD__: JSON.stringify(stamp) },
  server: {
    proxy: { '/api': 'http://localhost:8080' },
  },
  build: { outDir: 'dist', emptyOutDir: true },
})
