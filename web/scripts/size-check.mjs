import { execFileSync } from "node:child_process"
import { readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"

const assetReference =
  /<(?:script[^>]* src|link[^>]* rel="(?:modulepreload|stylesheet)"[^>]* href)="\/([^"]+)"/g
const allowedGrowth = 0.03
const lazyLibraries = {
  "AG Grid": "AG Grid: ",
  CodeMirror: "Unrecognized extension value in extension set",
  ProseMirror: "Inconsistent open depths",
}

export function firstLoadFiles(html) {
  return [
    "index.html",
    ...Array.from(html.matchAll(assetReference), (match) => match[1]),
  ]
}

export function sizeProblems({ bytes, budgetBytes, firstLoad, scripts }) {
  const problems = []
  const limit = Math.floor(budgetBytes * (1 + allowedGrowth))
  if (bytes > limit) {
    problems.push(
      `first load is ${bytes} gzip bytes, over the limit of ${limit} (bundle-budget.json ${budgetBytes} plus ${allowedGrowth * 100}%)`
    )
  }
  for (const [library, marker] of Object.entries(lazyLibraries)) {
    const holders = Object.keys(scripts).filter((file) =>
      scripts[file].includes(marker)
    )
    if (holders.length === 0) {
      problems.push(
        `no script contains "${marker}", so ${library} can no longer be detected; update its marker in scripts/size-check.mjs`
      )
    }
    for (const file of holders.filter((file) => firstLoad.includes(file))) {
      problems.push(`first load has ${library} in ${file}`)
    }
  }
  return problems
}

function gzipBytes(file) {
  return execFileSync("gzip", ["-6", "-c", file], { maxBuffer: 1 << 26 }).length
}

function main() {
  const web = join(import.meta.dirname, "..")
  const dist = join(web, "dist")
  const firstLoad = firstLoadFiles(
    readFileSync(join(dist, "index.html"), "utf8")
  )
  const bytes = firstLoad.reduce(
    (total, file) => total + gzipBytes(join(dist, file)),
    0
  )
  if (process.argv.includes("--bytes")) {
    console.log(bytes)
    return
  }
  const scripts = Object.fromEntries(
    readdirSync(join(dist, "assets"))
      .filter((name) => name.endsWith(".js"))
      .map((name) => [
        `assets/${name}`,
        readFileSync(join(dist, "assets", name), "utf8"),
      ])
  )
  const budget = JSON.parse(
    readFileSync(join(web, "bundle-budget.json"), "utf8")
  )
  console.log(
    `first load: ${firstLoad.length} files, ${bytes} gzip bytes (budget ${budget.firstLoadGzipBytes})`
  )
  const problems = sizeProblems({
    bytes,
    budgetBytes: budget.firstLoadGzipBytes,
    firstLoad,
    scripts,
  })
  for (const problem of problems) console.error(`size check: ${problem}`)
  if (problems.length > 0) process.exitCode = 1
}

if (import.meta.main) main()
