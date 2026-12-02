import { defineConfig } from 'vite'

export default defineConfig({
  build: {
    // go/api/static.go embeds this folder. Emptying it deletes the committed .gitkeep, and
    // public/.gitkeep puts it back: Vite copies public/ into every build.
    outDir: '../go/api/dist',
    emptyOutDir: true,
  },
  server: {
    // `make ui-dev` beside a running `gad serve`, which refuses any Host but its own:
    // changeOrigin sends that one.
    proxy: { '/api': { target: 'http://127.0.0.1:4321', changeOrigin: true } },
  },
})
