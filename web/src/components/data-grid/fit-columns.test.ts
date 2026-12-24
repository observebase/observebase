import { describe, expect, it, vi } from "vitest"

import { fitColumnsToContent } from "./fit-columns"

function fakeApi(destroyed = false) {
  const autoSizeColumns = vi.fn()
  const sizeColumnsToFit = vi.fn()
  const autoSizeAllColumns = vi.fn()
  const api = {
    isDestroyed: () => destroyed,
    autoSizeColumns,
    autoSizeAllColumns,
    sizeColumnsToFit,
  }
  return {
    api: api as unknown as Parameters<typeof fitColumnsToContent>[0],
    autoSizeColumns,
    autoSizeAllColumns,
    sizeColumnsToFit,
  }
}

describe("fitColumnsToContent", () => {
  it("sizes to the content and scales up to the grid width in one call", () => {
    const { api, autoSizeColumns } = fakeApi()
    fitColumnsToContent(api, 1000)
    expect(autoSizeColumns).toHaveBeenCalledOnce()
    expect(autoSizeColumns).toHaveBeenCalledWith({
      scaleUpToFitGridWidth: true,
    })
  })

  it("never decides the fill from widths read before the async autosize lands", () => {
    const { api, autoSizeAllColumns, sizeColumnsToFit } = fakeApi()
    fitColumnsToContent(api, 1000)
    fitColumnsToContent(api, 1000)
    expect(autoSizeAllColumns).not.toHaveBeenCalled()
    expect(sizeColumnsToFit).not.toHaveBeenCalled()
  })

  it("leaves the columns as they are while the width is unknown", () => {
    const { api, autoSizeColumns } = fakeApi()
    fitColumnsToContent(api, 0)
    expect(autoSizeColumns).not.toHaveBeenCalled()
  })

  it("does nothing once the grid is destroyed", () => {
    const { api, autoSizeColumns } = fakeApi(true)
    fitColumnsToContent(api, 1000)
    expect(autoSizeColumns).not.toHaveBeenCalled()
  })
})
