import { screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { renderRouted } from "@/test/app-router"

import { MoreMenu } from "./more-menu"
import { MovedToolsProvider } from "./moved-tools"

function menu(annotations: boolean) {
  return (
    <MovedToolsProvider
      value={[
        {
          key: "pin",
          name: "pin",
          item: <DropdownMenuItem>Pin to sidebar</DropdownMenuItem>,
        },
      ]}
    >
      <MoreMenu
        dashboardId="d1"
        annotations={
          annotations
            ? {
                names: ["add annotation", "annotation filter"],
                items: (
                  <>
                    <DropdownMenuItem>Add annotation</DropdownMenuItem>
                    <DropdownMenuItem>Annotations: All</DropdownMenuItem>
                  </>
                ),
              }
            : null
        }
        mayEdit
        mayDelete={false}
        detailsBlockedBy={null}
        onAddPanel={null}
        onEditJson={vi.fn()}
        duplicateBlockedBy={null}
        deleteBlockedBy={null}
        exportBlockedBy={null}
        onEditDetails={vi.fn()}
        onDuplicate={null}
        onDelete={vi.fn()}
        onExport={vi.fn()}
        onTvMode={vi.fn()}
        onTvModeFolder={null}
        cursorSync="crosshair"
        onCursorSyncChange={vi.fn()}
      />
    </MovedToolsProvider>
  )
}

describe("the dashboard's More menu", () => {
  it("lists the moved tools, then the annotation tools, before its own items", async () => {
    const { user } = renderRouted(menu(true))
    const button = await screen.findByRole("button", {
      name: /^More: pin, add annotation, annotation filter, edit details/,
    })
    await user.click(button)
    await screen.findByRole("menu")
    expect(
      screen
        .getAllByRole("menuitem")
        .slice(0, 4)
        .map((item) => item.textContent)
    ).toEqual([
      "Pin to sidebar",
      "Add annotation",
      "Annotations: All",
      "Edit details",
    ])
  })

  it("leaves the annotation group out when there is nothing to annotate", async () => {
    const { user } = renderRouted(menu(false))
    await user.click(
      await screen.findByRole("button", { name: /^More: pin, edit details/ })
    )
    await screen.findByRole("menu")
    expect(
      screen.queryByRole("menuitem", { name: "Add annotation" })
    ).toBeNull()
  })
})
