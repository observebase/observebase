import { resolve } from "node:path"
import { defineConfig } from "vitest/config"

process.env.TZ = "UTC"

const sharedSpecDir = resolve(import.meta.dirname, "../spec")

export default defineConfig({
  resolve: {
    alias: { "@": resolve(import.meta.dirname, "./src") },
  },
  server: {
    fs: { allow: [import.meta.dirname, sharedSpecDir] },
  },
  test: {
    environment: "happy-dom",
    include: ["src/**/*.test.{ts,tsx}"],
    setupFiles: ["src/test/setup.ts"],
    coverage: {
      provider: "v8",
      reporter: ["text-summary", "json-summary"],
      exclude: ["src/**/*.gen.ts", "src/test/**"],
      thresholds: {
        statements: 92,
        branches: 86,
        functions: 91,
        lines: 93,
        "src/audit/**": {
          statements: 96,
          branches: 95,
          functions: 97,
          lines: 98,
        },
        "src/connected-agents/**": {
          statements: 94,
          branches: 91,
          functions: 95,
          lines: 97,
        },
        "src/datasources/**": {
          statements: 94,
          branches: 90,
          functions: 92,
          lines: 95,
        },
        "src/logs/**": {
          statements: 92,
          branches: 86,
          functions: 91,
          lines: 94,
        },
        "src/panel-editor/**": {
          statements: 93,
          branches: 86,
          functions: 93,
          lines: 94,
        },
        "src/traces/**": {
          statements: 93,
          branches: 87,
          functions: 90,
          lines: 93,
        },
      },
    },
  },
})
