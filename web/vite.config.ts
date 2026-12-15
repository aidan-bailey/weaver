import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import path from 'path'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  clearScreen: false,
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // A key starting with ^ is a regular expression. This is nginx.conf's
      // /git location: it needs a repository UUID, so a namespace named
      // "git" (or any SPA path starting with /git) keeps its pages.
      '^/git/[0-9a-fA-F-]{36}/': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
})
