import { readFileSync } from "node:fs"

const core = new URL("../../web/", import.meta.url)

export default {
  ...JSON.parse(readFileSync(new URL(".prettierrc", core), "utf8")),
  tailwindStylesheet: new URL("src/index.css", core).pathname,
}
