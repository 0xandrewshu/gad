import { defineConfig } from 'vite'

export default defineConfig({
  build: {
    // go/web/web.go embeds this folder. Emptying it deletes the committed .gitkeep, and
    // public/.gitkeep puts it back: Vite copies public/ into every build.
    outDir: '../go/web/dist',
    emptyOutDir: true,
  },
})
