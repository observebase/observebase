import { resolve } from "node:path"

export const coreWeb = resolve(import.meta.dirname, "../../web")

export const aliases = {
  "@/edition": resolve(import.meta.dirname, "src/edition.ts"),
  "@/routeTree.gen": resolve(import.meta.dirname, "src/routeTree.gen.ts"),
  "@/edition/slots": resolve(coreWeb, "src/edition/slots.ts"),
}
