import { render } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { ResizeGrip } from "./arrange-handles"
import type { Block } from "./queries"
import type { Arrange } from "./use-arrange"

const arrange = {
  startResize: () => () => undefined,
  moveResize: () => undefined,
  endResize: () => undefined,
  cancelResize: () => undefined,
} as unknown as Arrange

function grip(kind: Block["kind"]) {
  const block = fixture(componentSchemas.ObservationBlock, { kind })
  const { container } = render(<ResizeGrip block={block} arrange={arrange} />)
  return container.firstElementChild
}

describe("the block resize grip", () => {
  it.each(["panel", "snapshot"] as const)(
    "sits above the caption row of a %s block, so it never covers the byline",
    (kind) => {
      const element = grip(kind)
      expect(element).toHaveClass("bottom-7")
      expect(element).not.toHaveClass("bottom-0")
    }
  )

  it.each(["text", "run"] as const)(
    "sits in the corner of a %s block",
    (kind) => {
      expect(grip(kind)).toHaveClass("bottom-0")
    }
  )
})
