import { screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { renderRouted } from "@/test/app-router"
import { openMenu, pickAction } from "@/test/menus"

import { MoreMenu } from "./more-menu"
import { MovedToolsProvider } from "./moved-tools"

function menu(annotations: boolean, mayEdit = true) {
  return (
    <MovedToolsProvider
      value={[
        {
          key: "share",
          item: <DropdownMenuItem>Share</DropdownMenuItem>,
        },
      ]}
    >
      <MoreMenu
        dashboardId="d1"
        annotations={
          annotations ? (
            <>
              <DropdownMenuItem>Add annotation</DropdownMenuItem>
              <DropdownMenuItem>Annotations: All</DropdownMenuItem>
            </>
          ) : null
        }
        mayEdit={mayEdit}
        mayDelete={mayEdit}
        detailsBlockedBy={null}
        onAddPanel={mayEdit ? vi.fn() : null}
        onEditJson={vi.fn()}
        duplicateBlockedBy={null}
        deleteBlockedBy={null}
        exportBlockedBy={null}
        onEditDetails={vi.fn()}
        onDuplicate={mayEdit ? vi.fn() : null}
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

function shownItems() {
  return screen.getAllByRole("menuitem").map((item) => item.textContent)
}

describe("the dashboard's three-dot menu", () => {
  it("lists the moved tools, then what is added often, then the submenus and delete last", async () => {
    const { user } = renderRouted(menu(true))
    await openMenu(user)
    expect(shownItems()).toEqual([
      "Share",
      "Add panel",
      "Add annotation",
      "Annotations: All",
      "Edit details",
      "Duplicate...",
      "Pin to sidebar",
      "Open on sign-in",
      "Display",
      "Export",
      "Code",
      "Delete dashboard...",
    ])
  })

  it.each([
    ["Display", "TV mode"],
    ["Export", "Print or save as PDF"],
    ["Export", "Download as image"],
    ["Code", "Edit Spec JSON"],
    ["Code", "Export spec JSON"],
    ["Code", "Dashboards as code"],
  ])("keeps under %s: %s", async (group, item) => {
    const { user } = renderRouted(menu(false))
    await pickAction(user, group)
    expect(
      await screen.findByRole("menuitem", { name: item })
    ).toBeInTheDocument()
  })

  it("offers a viewer nothing that changes the dashboard", async () => {
    const { user } = renderRouted(menu(false, false))
    await openMenu(user)
    expect(shownItems()).toEqual([
      "Share",
      "Pin to sidebar",
      "Open on sign-in",
      "Display",
      "Export",
      "Code",
    ])
    await user.click(screen.getByRole("menuitem", { name: "Code" }))
    await screen.findByRole("menuitem", { name: "Export spec JSON" })
    expect(
      screen.queryByRole("menuitem", { name: "Edit Spec JSON" })
    ).toBeNull()
  })
})
