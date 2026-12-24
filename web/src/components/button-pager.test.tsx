import { render } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { ButtonPager } from "./button-pager"
import type { ButtonPaging } from "./use-button-paging"

function pagerAt(page: number, total: number) {
  const onPage = vi.fn<(page: number) => void>()
  const paging: ButtonPaging = {
    page,
    pageSize: 50,
    navigation: { kind: "buttons", onPage, onPageSize: vi.fn() },
  }
  render(
    <ButtonPager paging={paging} total={total} noun="teams" busy={false} />
  )
  return onPage
}

describe("ButtonPager", () => {
  it("moves to the last page when the page it is on has gone", () => {
    expect(pagerAt(3, 100)).toHaveBeenCalledExactlyOnceWith(2)
  })

  it("stays on a page that has rows", () => {
    expect(pagerAt(2, 100)).not.toHaveBeenCalled()
  })

  it("stays put while there is no total to measure against", () => {
    expect(pagerAt(3, 0)).not.toHaveBeenCalled()
  })
})
