import { resolve } from "node:path"
import { defineConfig, mergeConfig } from "vitest/config"

import core from "../../web/vitest.config.ts"
import { aliases, coreWeb } from "./aliases.ts"

const root = import.meta.dirname

export default mergeConfig(
  { resolve: core.resolve, test: { environment: "happy-dom" } },
  defineConfig({
    root,
    resolve: {
      alias: Object.entries(aliases).map(([name, replacement]) => ({
        find: new RegExp(`^${name}$`),
        replacement,
      })),
    },
    server: { fs: { allow: [root, coreWeb, resolve(coreWeb, "../spec")] } },
    test: {
      include: ["src/**/*.test.{ts,tsx}"],
      fsModuleCachePath: resolve(coreWeb, "node_modules/.vitest-cache-ee"),
      testTimeout: 20_000,
      setupFiles: [resolve(coreWeb, "src/test/setup.ts")],
    },
  })
)
