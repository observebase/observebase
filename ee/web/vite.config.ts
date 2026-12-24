import { resolve } from "node:path"
import { physical, rootRoute } from "@tanstack/virtual-file-routes"
import { defineConfig, mergeConfig, type Plugin } from "vite"

import { webConfig } from "../../web/vite.config.ts"
import { aliases, coreWeb } from "./aliases.ts"

const src = resolve(import.meta.dirname, "src")

const enterpriseClasses: Plugin = {
  name: "enterprise-tailwind-classes",
  enforce: "pre",
  transform: {
    filter: { id: /[\\/]web[\\/]src[\\/]index\.css$/ },
    handler: (css) => `${css}\n@source ${JSON.stringify(src)};\n`,
  },
}

export default defineConfig(
  mergeConfig(
    webConfig({
      routesDirectory: resolve(coreWeb, "src/routes"),
      generatedRouteTree: resolve(src, "routeTree.gen.ts"),
      virtualRouteConfig: rootRoute("__root.tsx", [
        physical("."),
        physical("../../../ee/web/src/routes"),
      ]),
    }),
    {
      root: coreWeb,
      plugins: [enterpriseClasses],
      resolve: {
        alias: Object.entries(aliases).map(([name, replacement]) => ({
          find: new RegExp(`^${name}$`),
          replacement,
        })),
      },
      build: {
        outDir: resolve(import.meta.dirname, "dist"),
        emptyOutDir: true,
      },
    }
  )
)
