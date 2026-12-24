import { writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

import { chromium } from "@playwright/test"

const publicDir = resolve(dirname(fileURLToPath(import.meta.url)), "../public")

const ground = "#131417"
const base = "#3fd0c9"
const favicon = { upper: "#6b6e77", middle: "#8b8e97", scale: 0.86 }
const appIcon = { upper: "#3a3d44", middle: "#5c5f68", scale: 0.82 }

function layers({ upper, middle, scale }) {
  return `<g transform="translate(32 32.5) scale(${scale}) translate(-32 -32.5)"><rect x="8" y="12" width="20" height="9" rx="4.5" fill="${upper}"/><rect x="32" y="12" width="11" height="9" rx="4.5" fill="${upper}"/><circle cx="51.5" cy="16.5" r="4.5" fill="${base}"/><rect x="8" y="27" width="30" height="9" rx="4.5" fill="${middle}"/><rect x="42" y="27" width="14" height="9" rx="4.5" fill="${middle}"/><rect x="8" y="42" width="48" height="11" rx="5.5" fill="${base}"/></g>`
}

function iconSvg(size, rounded) {
  const corner = rounded ? ` rx="15"` : ""
  const dimensions =
    size === undefined ? "" : ` width="${size}" height="${size}"`
  return `<svg xmlns="http://www.w3.org/2000/svg"${dimensions} viewBox="0 0 64 64"><rect width="64" height="64"${corner} fill="${ground}"/>${layers(rounded ? favicon : appIcon)}</svg>`
}

const faviconSvg = iconSvg(undefined, true)

const pngs = [
  { file: "favicon-16.png", size: 16, rounded: true },
  { file: "favicon-32.png", size: 32, rounded: true },
  { file: "apple-touch-icon.png", size: 180, rounded: false },
]

const written = [join(publicDir, "favicon.svg")]
writeFileSync(written[0], faviconSvg + "\n")

const browser = await chromium.launch()
try {
  for (const { file, size, rounded } of pngs) {
    const context = await browser.newContext({
      viewport: { width: size, height: size },
      deviceScaleFactor: 1,
    })
    const page = await context.newPage()
    await page.setContent(
      `<html><body style="margin:0;background:transparent">${iconSvg(size, rounded)}</body></html>`
    )
    const path = join(publicDir, file)
    await page.screenshot({
      path,
      omitBackground: true,
      clip: { x: 0, y: 0, width: size, height: size },
    })
    await context.close()
    written.push(path)
  }
} finally {
  await browser.close()
}

for (const path of written) {
  console.log(path)
}
