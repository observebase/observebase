import { render } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { DatasourceLogo } from "./datasource-logo"
import opensearchDark from "./logos/opensearch-mark-dark.svg"
import opensearch from "./logos/opensearch-mark.svg"

function logoImages(type: string): HTMLImageElement[] {
  const { container } = render(<DatasourceLogo type={type} />)
  return [...container.querySelectorAll("img")]
}

describe("DatasourceLogo", () => {
  it("shows OpenSearch the light mark in the light theme and the dark mark in the dark theme", () => {
    const [light, dark] = logoImages("opensearch")
    expect(light).toHaveAttribute("src", opensearch)
    expect(light).toHaveClass("dark:hidden")
    expect(light).not.toHaveClass("hidden")
    expect(dark).toHaveAttribute("src", opensearchDark)
    expect(dark).toHaveClass("hidden", "dark:block")
  })

  it.each(["prometheus", "opensearch"])(
    "hides the %s logo from assistive technology and keeps it at 14px",
    (type) => {
      for (const img of logoImages(type)) {
        expect(img).toHaveAttribute("alt", "")
        expect(img).toHaveAttribute("aria-hidden", "true")
        expect(img).toHaveClass("size-3.5", "shrink-0", "object-contain")
      }
    }
  )

  it.each(["graphite", "constructor", ""])(
    "renders nothing for the unknown type %j",
    (type) => {
      const { container } = render(<DatasourceLogo type={type} />)
      expect(container).toBeEmptyDOMElement()
    }
  )
})
