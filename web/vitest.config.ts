import path from "node:path"
import { defineConfig, mergeConfig } from "vitest/config"
import vite from "./vite.config"
export default mergeConfig(vite, defineConfig({
  server: { fs: { allow: [path.resolve(import.meta.dirname, "..")] } }, // the pane tests import examples/panes/*.html?raw
  test: { environment: "jsdom", include: ["src/**/*.test.{ts,tsx}"] },
}))
