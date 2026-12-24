import { defineConfig, globalIgnores } from "eslint/config"

import core from "../../web/eslint.config.js"

export default defineConfig([
  globalIgnores(["dist", "src/routeTree.gen.ts"]),
  core,
  {
    files: ["src/**/*.{ts,tsx}"],
    languageOptions: {
      parserOptions: { tsconfigRootDir: import.meta.dirname },
    },
  },
])
