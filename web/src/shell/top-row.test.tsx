import { screen } from "@testing-library/react"
import { createPortal } from "react-dom"
import { useState } from "react"
import { expect, it } from "vitest"

import { renderWithProviders } from "@/test/render"
import { fakeApi } from "@/test/signed-in"

import { TopRow } from "./top-row"

function PageWithActions() {
  const [host, setHost] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <TopRow
        setActionsHost={setHost}
        setLeadHost={() => undefined}
        setTitleHost={() => undefined}
        crumbHidden
        inbox
      />
      {host === null
        ? null
        : createPortal(<button type="button">More actions</button>, host)}
    </>
  )
}

it("puts the Inbox bell at the far right, after the page's actions", async () => {
  fakeApi({})
  renderWithProviders(<PageWithActions />, { route: { path: "/", url: "/" } })
  await screen.findByRole("button", { name: "More actions" })
  expect(
    screen
      .getAllByRole("button")
      .map((button) => button.getAttribute("aria-label") ?? button.textContent)
  ).toEqual(["More actions", "Inbox"])
})
