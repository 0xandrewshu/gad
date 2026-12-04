import { defineConfig } from 'vite'

export default defineConfig({
  build: {
    // go/api/static.go embeds this folder. Emptying it deletes the committed .gitkeep, and
    // public/.gitkeep puts it back: Vite copies public/ into every build.
    outDir: '../go/api/dist',
    emptyOutDir: true,
  },
})
