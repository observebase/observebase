import { describe, expect, it } from "vitest"

import { firstLoadFiles, sizeProblems } from "../scripts/size-check.mjs"

const scripts = {
  "assets/index.js": "app",
  "assets/grid.js": "AG Grid: ",
  "assets/editor.js": "Unrecognized extension value in extension set",
  "assets/page-editor.js": "Inconsistent open depths",
}

const input = {
  bytes: 1030,
  budgetBytes: 1000,
  firstLoad: ["index.html", "assets/index.js"],
  scripts,
}

describe("firstLoadFiles", () => {
  it("lists the page and every script, module preload and stylesheet it names", () => {
    const html = [
      '<link rel="icon" href="/favicon.svg" />',
      '<script src="/theme-init.js"></script>',
      '<script type="module" crossorigin src="/assets/index.js"></script>',
      '<link rel="modulepreload" crossorigin href="/assets/vendor.js">',
      '<link rel="stylesheet" crossorigin href="/assets/index.css">',
    ].join("\n")

    expect(firstLoadFiles(html)).toEqual([
      "index.html",
      "theme-init.js",
      "assets/index.js",
      "assets/vendor.js",
      "assets/index.css",
    ])
  })
})

describe("sizeProblems", () => {
  it("accepts growth of up to 3% with each library loaded on demand", () => {
    expect(sizeProblems(input)).toEqual([])
  })

  it("rejects growth over 3%", () => {
    expect(sizeProblems({ ...input, bytes: 1031 })).toEqual([
      expect.stringContaining("over the limit of 1030"),
    ])
  })

  it.each([
    ["assets/grid.js", "AG Grid"],
    ["assets/editor.js", "CodeMirror"],
    ["assets/page-editor.js", "ProseMirror"],
  ])("rejects %s on first load", (file, library) => {
    expect(
      sizeProblems({ ...input, firstLoad: [...input.firstLoad, file] })
    ).toEqual([`first load has ${library} in ${file}`])
  })

  it("rejects a marker that no script contains", () => {
    expect(
      sizeProblems({
        ...input,
        scripts: { ...scripts, "assets/grid.js": "renamed" },
      })
    ).toEqual([expect.stringContaining("AG Grid can no longer be detected")])
  })
})
