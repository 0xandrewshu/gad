import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [tailwindcss()],
  // `@/` is src/, as shadcn/ui's components import it (components.json; tsconfig.json's paths says the same).
  // A file path, not the URL's: a space in the checkout's path is %20 in the URL.
  resolve: { alias: { '@': decodeURIComponent(new URL('./src', import.meta.url).pathname) } },
  build: {
    // go/web/web.go embeds this folder. Emptying it deletes the committed .gitkeep, and
    // public/.gitkeep puts it back: Vite copies public/ into every build.
    outDir: '../go/web/dist',
    emptyOutDir: true,
  },
})
