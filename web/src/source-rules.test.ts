import { globSync, readFileSync } from "node:fs"
import { resolve } from "node:path"

import { describe, expect, it } from "vitest"

function textsOf(
  pick: (file: string) => boolean,
  folder = "."
): Record<string, string> {
  const root = resolve(import.meta.dirname, folder)
  return Object.fromEntries(
    globSync("**/*.{ts,tsx}", { cwd: root })
      .filter(pick)
      .sort()
      .map((file) => [
        `${folder}/${file}`,
        readFileSync(resolve(root, file), "utf8"),
      ])
  )
}

const isTest = (file: string) => /\.test\.tsx?$/.test(file)

const isShipped = (file: string) =>
  !isTest(file) && !file.endsWith(".gen.ts") && !file.startsWith("test/")

const sources = textsOf(isShipped)

const tests = textsOf(isTest)

const files = Object.entries(sources)

function resolved(file: string, target: string): string {
  const parts = file.split("/").slice(1, -1)
  for (const part of target.split("/")) {
    if (part !== "..") {
      if (part !== ".") parts.push(part)
    } else if (parts.length > 0 && parts.at(-1) !== "..") parts.pop()
    else parts.push("..")
  }
  return parts.join("/")
}

function offenders(pick: (file: string) => boolean, pattern: RegExp): string[] {
  return files
    .filter(([file, text]) => pick(file) && pattern.test(text))
    .map(([file]) => file)
}

describe("the Spec boundary", () => {
  it("is imported by the app only through src/spec/index.ts", () => {
    expect(
      offenders(
        (file) => !file.startsWith("./spec/"),
        /from "@\/spec\/|import\("@\/spec\//
      )
    ).toEqual([])
  })

  it("is not reached by a relative import from outside src/spec", () => {
    const relative = /(?:from|import\()\s*"(\.{1,2}\/[^"]*)"/g
    const reaching = files
      .filter(([file]) => !file.startsWith("./spec/"))
      .filter(([file, text]) =>
        [...text.matchAll(relative)].some(([, target]) => {
          const path = resolved(file, target ?? "")
          return path === "spec" || path.startsWith("spec/")
        })
      )
      .map(([file]) => file)
    expect(reaching).toEqual([])
  })

  it("keeps src/spec free of app imports", () => {
    expect(
      offenders((file) => file.startsWith("./spec/"), /from "(@\/|\.\.\/)/)
    ).toEqual([])
  })
})

describe("module names", () => {
  it("never share a component's name with a .ts file", () => {
    const names = new Set(files.map(([file]) => file))
    const shared = files
      .map(([file]) => file)
      .filter((file) => file.endsWith(".tsx") && names.has(file.slice(0, -1)))
    expect(shared).toEqual([])
  })
})

describe("text sizes", () => {
  it("come from the theme sizes, whose line heights centre the text", () => {
    expect(offenders(() => true, /text-\[1[0-3]px\]/)).toEqual([])
  })
})

describe("the words for a state", () => {
  it("come from src/lib/copy.ts when no model is connected or a load failed", () => {
    expect(
      offenders(
        (file) => file !== "./lib/copy.ts",
        /no model (?:is )?(?:connected|configured)|(?:could|did) not load|could not be loaded|failed to load/i
      )
    ).toEqual([])
  })
})

describe("a Select", () => {
  it("has no finalFocus, which would steal focus from the next Select", () => {
    expect(
      offenders(() => true, /<SelectContent\b[^>]*\bfinalFocus\b/)
    ).toEqual([])
  })
})

describe("test files", () => {
  it("load the app before their first case, not inside its time limit", () => {
    const loading = Object.entries(tests)
      .filter(([, text]) => /import\(\s*"@\/test\//.test(text))
      .map(([file]) => file)
    expect(loading).toEqual([])
  })
})

const lineBudget = 800

const filesOverBudget: Record<string, number> = {
  "./chat/request-turn.tsx": 912,
  "./conversation/use-composer.ts": 1099,
  "./lib/units.ts": 831,
  "./panels/barchart/barchart-model.ts": 1117,
  "./panels/barchart/barchart-panel.tsx": 861,
  "./panels/geomap/geo-model.ts": 1422,
  "./panels/geomap/geomap-panel.tsx": 850,
  "./panels/heatmap/heatmap-model.ts": 1002,
  "./panels/logs/logs-panel.tsx": 1115,
  "./panels/table/table-panel.tsx": 1072,
  "./panels/timeseries/timeseries-panel.tsx": 1200,
  "./panels/traces/traces-panel.tsx": 1478,
  "./panels/xychart/xy-model.ts": 809,
  "./runs/evidence-rail.tsx": 859,
  "./traces/trace-page.tsx": 991,
  "./traces/traces-page.tsx": 929,
}

const shippedSources = { ...sources, ...textsOf(isShipped, "../../ee/web/src") }

function lineCount(text: string): number {
  return text.split("\n").length - 1
}

describe("the length of a source file", () => {
  const lengths = Object.entries(shippedSources).map(
    ([file, text]) => [file, lineCount(text)] as const
  )

  it("stays within the line budget, or at its listed length when it was over it already", () => {
    expect(
      Object.fromEntries(lengths.filter(([, lines]) => lines > lineBudget)),
      `split a new or grown file by responsibility instead of listing it, and lower or remove the entry in filesOverBudget of a file that shrank`
    ).toEqual(filesOverBudget)
  })
})
