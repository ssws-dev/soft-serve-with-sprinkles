/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],

  // The UI is served from the root of the Soft Serve HTTP server.
  base: '/',

  build: {
    // Emit straight into the Go embed package so `go build` bakes the UI into
    // the single binary. See pkg/webui/embed.go.
    outDir: '../pkg/webui/dist',
    emptyOutDir: true,
  },

  server: {
    port: 5173,
    proxy: {
      // In dev, run `go run ./cmd/soft serve` and let Vite proxy the JSON API
      // (Phase 2) to the Go HTTP server while serving the UI with hot reload.
      '/api': 'http://localhost:23232',
    },
  },

  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
  },
})
