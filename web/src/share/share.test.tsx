import { render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import {
  DropdownMenu,
  DropdownMenuContent,
} from "@/components/ui/dropdown-menu"
import type { Folder } from "@/folders/queries"
import type { Dashboard } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import { problem, serveApi } from "@/test/api-routes"
import { me, renderAuthed } from "@/test/authed-render"

import { accessRows, canManageAccess, manageNote } from "./access-rows"
import { publishAudience, publishTargets } from "./publish"
import { ShareItem, ShareToggle, SharePane } from "./share-pane"
import {
  dashboardShareUrl,
  linkHint,
  panelChoices,
  panelShareUrl,
  sharedPanelId,
} from "./share-links"

const folderId = "33333333-3333-4333-8333-333333333333"
const dashboardId = "11111111-1111-4111-8111-111111111111"

function folder(partial: Partial<Folder>): Folder {
  return fixture(componentSchemas.Folder, {
    id: folderId,
    title: "Payments",
    created_by: null,
    ...partial,
  })
}

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  variables: [{ name: "env", type: "custom", options: ["prod", "dev"] }],
  panels: [
    {
      id: "b",
      type: "stat",
      title: "Errors",
      gridPos: { x: 6, y: 0, w: 6, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 1" }],
    },
    {
      id: "a",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 6, h: 4 },
      content: "hi",
    },
    {
      id: "r",
      type: "row",
      title: "More",
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [
        {
          id: "c",
          type: "stat",
          gridPos: { x: 0, y: 5, w: 6, h: 4 },
          datasource: "ch",
          queries: [{ query: "SELECT 2" }],
        },
      ],
    },
  ],
} as Dashboard

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("share links", () => {
  const dashboard = { id: "d1", title: "Checkout API" }
  const search = { from: "now-6h", to: "now", "var-env": ["prod"], panel: "x" }

  it.each([
    [{ time: true, variables: true }, "?from=now-6h&to=now&var-env=prod"],
    [{ time: false, variables: true }, "?var-env=prod"],
    [{ time: true, variables: false }, "?from=now-6h&to=now"],
    [{ time: false, variables: false }, ""],
  ])("keeps only the chosen state in a dashboard link", (options, query) => {
    expect(dashboardShareUrl("https://o.io", dashboard, search, options)).toBe(
      `https://o.io/d/d1/checkout-api${query}`
    )
  })

  it("adds the panel to a panel link", () => {
    expect(
      panelShareUrl("https://o.io", dashboard, "p1", search, {
        time: false,
        variables: false,
      })
    ).toBe("https://o.io/d/d1/checkout-api?panel=p1")
  })

  it("lists linkable panels in layout order, including those inside rows", () => {
    expect(panelChoices(spec)).toEqual([
      { id: "a", title: "Notes" },
      { id: "b", title: "Errors" },
      { id: "c", title: "c" },
    ])
  })

  it.each([
    ["b", "a", "b"],
    ["gone", "c", "c"],
    [undefined, "gone", "a"],
  ])(
    "shares the chosen, then the viewed, then the first panel",
    (chosen, viewed, id) => {
      expect(sharedPanelId(panelChoices(spec), chosen, viewed)).toBe(id)
    }
  )

  it("has no panel to share on an empty dashboard", () => {
    expect(sharedPanelId([], "a", "b")).toBeUndefined()
  })

  it.each([
    [true, "Only you can open this link until you publish the dashboard."],
    [false, expect.stringContaining("Links need sign-in")],
  ])("hints who can open the link", (personal, hint) => {
    expect(linkHint(personal)).toEqual(hint)
  })
})

describe("publish", () => {
  it("offers only folders the reader may move into", () => {
    const open = folder({ id: "a", allowed_actions: ["move_into"] })
    const closed = folder({ id: "b", allowed_actions: ["rename"] })
    expect(publishTargets([open, closed])).toEqual([open])
  })

  it.each([
    [
      { admins_only: true },
      "Payments is Admins only, so only instance admins can open it.",
    ],
    [{ restricted: false }, expect.stringContaining("Everyone on this server")],
    [
      { restricted: true, grantees: ["Ana", "sre"], grantee_count: 5 },
      expect.stringContaining("(Ana, sre and 3 more)"),
    ],
    [
      { restricted: true, grantees: ["Ana"], grantee_count: 1 },
      expect.stringContaining("(Ana)"),
    ],
    [
      { restricted: true, grantees: [], grantee_count: 0 },
      expect.stringContaining("(nobody)"),
    ],
  ])("describes who will open a published dashboard", (partial, text) => {
    expect(publishAudience(folder(partial))).toEqual(text)
  })
})

describe("accessRows", () => {
  const ada = {
    id: "u1",
    name: "Ada",
    email: "ada@example.com",
    role: "editor" as const,
  }
  const bob = {
    id: "u2",
    name: "Bob",
    email: "bob@example.com",
    role: "viewer" as const,
  }

  it("shows everyone by role for an open folder", () => {
    const rows = accessRows(
      folder({}),
      { restricted: false, admins_only: false, entries: [] },
      me,
      null
    )
    expect(rows.map((row) => row.name)).toEqual([
      "Everyone, by role",
      "Instance admins",
    ])
  })

  it("shows only instance admins for an Admins-only folder", () => {
    const rows = accessRows(
      folder({}),
      { restricted: true, admins_only: true, entries: [] },
      me,
      null
    )
    expect(rows.map((row) => row.key)).toEqual(["instance-admins"])
  })

  it("lists users, groups and the unlisted creator of a restricted folder", () => {
    const rows = accessRows(
      folder({ created_by: { kind: "user", id: "u1", name: "Ada" } }),
      {
        restricted: true,
        admins_only: false,
        entries: [
          { kind: "user", user: bob, level: "view" },
          { kind: "group", group: "sre", member_count: 1, level: "edit" },
          { kind: "group", level: "comment" },
          {
            kind: "group",
            group: "On call",
            team_id: "t1",
            member_count: 2,
            level: "view",
          },
        ],
      },
      me,
      "Okta"
    )
    expect(rows).toEqual([
      {
        key: "user:u2",
        name: "Bob",
        detail: "bob@example.com",
        level: "View",
        user: true,
      },
      {
        key: "group:sre",
        name: "sre",
        detail: "Group from Okta, 1 user",
        level: "Edit",
        user: false,
      },
      {
        key: "group:",
        name: "",
        detail: "Group from Okta, 0 users",
        level: "Comment",
        user: false,
      },
      {
        key: "team:t1",
        name: "On call",
        detail: "User group, 2 users",
        level: "View",
        user: false,
      },
      {
        key: "creator:user:u1",
        name: "Ada",
        detail: "Created this folder, you",
        level: "Admin",
        user: true,
      },
      expect.objectContaining({ key: "instance-admins" }),
    ])
  })

  it("marks the reader and leaves out a creator already listed", () => {
    const rows = accessRows(
      folder({
        created_by: { kind: "service_account", id: "s1", name: "bot" },
      }),
      {
        restricted: true,
        admins_only: false,
        entries: [{ kind: "user", user: ada, level: "admin" }],
      },
      me,
      null
    )
    expect(rows.map((row) => row.detail)).toEqual([
      "ada@example.com, you",
      "Created this folder",
      "Always have access",
    ])
    expect(
      accessRows(
        folder({ created_by: { kind: "user", id: "u1", name: "Ada" } }),
        {
          restricted: true,
          admins_only: false,
          entries: [{ kind: "user", user: ada, level: "admin" }],
        },
        me,
        null
      ).map((row) => row.key)
    ).toEqual(["user:u1", "instance-admins"])
  })

  it.each([
    [{ general: false }, true, true],
    [{ general: true }, true, false],
    [{ general: false }, false, false],
  ])(
    "lets only managers of a non-General folder manage access",
    (f, manage, can) => {
      expect(canManageAccess(f, manage)).toBe(can)
    }
  )

  it("explains why access cannot change here", () => {
    const general = { title: "General", general: true }
    const payments = { title: "Payments", general: false }
    expect(manageNote(general, true)).toBe(
      "General is open to everyone, so it has no access list to change. Only Admins create public links there."
    )
    expect(manageNote(payments, true)).toBe(
      "Only users who manage Payments can add users to it or create public links."
    )
    expect(manageNote(general, false)).toBe(
      "General is open to everyone, so it has no access list to change."
    )
    expect(manageNote(payments, false)).toBe(
      "Only users who manage Payments can add users to it."
    )
  })
})

describe("SharePane", () => {
  const search = { from: "now-6h", vars: { env: ["prod"] } }

  it("builds a link with the time range and variables the reader chooses", async () => {
    serveApi({
      [`GET /folders/${folderId}`]: folder({ restricted: false }),
      [`GET /folders/${folderId}/permissions`]: {
        restricted: false,
        admins_only: false,
        entries: [],
      },
      "GET /instance": {},
    })
    const { user } = renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={search}
        folder={{
          id: folderId,
          title: "Payments",
          general: false,
          personal: false,
        }}
        canManage={false}
      />
    )
    const link = await screen.findByRole("textbox", { name: "Dashboard link" })
    expect(link).toHaveValue(
      `${location.origin}/d/${dashboardId}/checkout?from=now-6h&to=now&var-env=prod`
    )
    expect(screen.getByText("env")).toBeInTheDocument()
    await user.click(
      screen.getByRole("checkbox", { name: /Include variable values/ })
    )
    await user.click(
      screen.getByRole("checkbox", { name: /Include the time range/ })
    )
    expect(link).toHaveValue(`${location.origin}/d/${dashboardId}/checkout`)

    expect(screen.getByRole("combobox", { name: "Panel" })).toHaveTextContent(
      "Notes"
    )
    await user.click(screen.getByRole("combobox", { name: "Panel" }))
    await user.click(await screen.findByRole("option", { name: "Errors" }))
    expect(screen.getByRole("combobox", { name: "Panel" })).toHaveTextContent(
      "Errors"
    )

    expect(await screen.findByText("Everyone, by role")).toBeInTheDocument()
    expect(
      screen.getByText(/Only users who manage Payments/)
    ).toBeInTheDocument()
    expect(screen.queryByText("Public links")).not.toBeInTheDocument()
  })

  it("lets a manager change folder access and create public links", async () => {
    serveApi({
      [`GET /folders/${folderId}`]: folder({ restricted: true }),
      [`GET /folders/${folderId}/permissions`]: {
        restricted: true,
        admins_only: false,
        entries: [
          { kind: "group", group: "sre", member_count: 2, level: "edit" },
        ],
      },
      "GET /instance": { oidc_provider_name: "Okta" },
      [`GET /dashboards/${dashboardId}/public-links`]: { public_links: [] },
    })
    renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={{ ...spec, panels: [] }}
        search={{ vars: {} }}
        folder={{
          id: folderId,
          title: "Payments",
          general: false,
          personal: false,
        }}
        canManage
      />
    )
    expect(
      await screen.findByText("Group from Okta, 2 users")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Manage folder access" })
    ).toHaveAttribute("href", `/f/${folderId}?settings=1`)
    expect(screen.getByText("Public links")).toBeInTheDocument()
    expect(screen.queryByText("Link to one panel")).not.toBeInTheDocument()
  })

  it("offers a retry when who has access cannot load", async () => {
    let fail = true
    serveApi({
      [`GET /folders/${folderId}`]: () =>
        fail ? problem(500, "internal") : folder({ restricted: false }),
      [`GET /folders/${folderId}/permissions`]: {
        restricted: false,
        admins_only: false,
        entries: [],
      },
      "GET /instance": {},
    })
    const { user } = renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={{ vars: {} }}
        folder={{
          id: folderId,
          title: "General",
          general: true,
          personal: false,
        }}
        canManage={false}
      />
    )
    expect(
      await screen.findByText("Could not load who has access")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    expect(await screen.findByText("Everyone, by role")).toBeInTheDocument()
    expect(screen.getByText(/General is open to everyone/)).toBeInTheDocument()
  })

  it("publishes a personal dashboard to the chosen folder after confirming", async () => {
    const api = serveApi({
      "GET /folders": {
        folders: [
          folder({
            id: "f-a",
            title: "Alpha",
            allowed_actions: ["move_into"],
            restricted: false,
          }),
          folder({
            id: "f-b",
            title: "Beta",
            allowed_actions: ["move_into"],
            admins_only: true,
          }),
          folder({ id: "f-c", title: "Closed", allowed_actions: [] }),
        ],
      },
      [`PATCH /dashboards/${dashboardId}`]: {},
    })
    const { user } = renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={{ vars: {} }}
        folder={{
          id: "mine",
          title: "My Dashboards",
          general: false,
          personal: true,
        }}
        canManage
      />
    )
    expect(
      await screen.findByText(
        "Only you can open this link until you publish the dashboard."
      )
    ).toBeInTheDocument()
    const picker = await screen.findByRole("combobox", {
      name: "Folder to publish to",
    })
    expect(picker).toHaveTextContent("Alpha")
    await user.click(picker)
    expect(
      screen.queryByRole("option", { name: "Closed" })
    ).not.toBeInTheDocument()
    await user.click(await screen.findByRole("option", { name: "Beta" }))
    expect(
      screen.getByText(
        "Beta is Admins only, so only instance admins can open it."
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Publish" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(within(dialog).getByText("Publish to Beta?")).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole("button", { name: "Publish to Beta" })
    )
    await waitFor(() =>
      expect(api.calls("PATCH", `/dashboards/${dashboardId}`)[0]?.body).toEqual(
        {
          folder_id: "f-b",
        }
      )
    )
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("closes the confirmation when publishing fails", async () => {
    serveApi({
      "GET /folders": {
        folders: [
          folder({ id: "f-a", title: "Alpha", allowed_actions: ["move_into"] }),
        ],
      },
      [`PATCH /dashboards/${dashboardId}`]: problem(403, "forbidden"),
    })
    const { user } = renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={{ vars: {} }}
        folder={{
          id: "mine",
          title: "My Dashboards",
          general: false,
          personal: true,
        }}
        canManage={false}
      />
    )
    await user.click(await screen.findByRole("button", { name: "Publish" }))
    await user.click(
      await screen.findByRole("button", { name: "Publish to Alpha" })
    )
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("says when there is no shared folder to publish to", async () => {
    serveApi({ "GET /folders": { folders: [] } })
    renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={{ vars: {} }}
        folder={{
          id: "mine",
          title: "My Dashboards",
          general: false,
          personal: true,
        }}
        canManage={false}
      />
    )
    expect(
      await screen.findByText(/You cannot edit any shared folder yet/)
    ).toBeInTheDocument()
  })

  it("retries loading the folders", async () => {
    let fail = true
    serveApi({
      "GET /folders": () => (fail ? problem(500, "internal") : { folders: [] }),
    })
    const { user } = renderAuthed(
      <SharePane
        dashboardId={dashboardId}
        spec={spec}
        search={{ vars: {} }}
        folder={{
          id: "mine",
          title: "My Dashboards",
          general: false,
          personal: true,
        }}
        canManage={false}
      />
    )
    expect(
      await screen.findByText("Could not load your folders")
    ).toBeInTheDocument()
    fail = false
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    expect(
      await screen.findByText(/You cannot edit any shared folder yet/)
    ).toBeInTheDocument()
  })
})

describe("ShareToggle", () => {
  it("toggles the share pane", () => {
    const onToggle = vi.fn()
    render(<ShareToggle pressed onToggle={onToggle} />)
    const button = screen.getByRole("button", { name: "Share" })
    expect(button).toHaveAttribute("aria-pressed", "true")
    button.click()
    expect(onToggle).toHaveBeenCalledOnce()
  })
})

describe("ShareItem", () => {
  it("toggles the share pane from the More menu", () => {
    const onToggle = vi.fn()
    render(
      <DropdownMenu open>
        <DropdownMenuContent>
          <ShareItem onToggle={onToggle} />
        </DropdownMenuContent>
      </DropdownMenu>
    )
    screen.getByRole("menuitem", { name: "Share" }).click()
    expect(onToggle).toHaveBeenCalledOnce()
  })

  it("says why it is off while the layout is unsaved", () => {
    render(
      <DropdownMenu open>
        <DropdownMenuContent>
          <ShareItem
            disabled
            disabledReason="finish the layout first"
            onToggle={vi.fn()}
          />
        </DropdownMenuContent>
      </DropdownMenu>
    )
    expect(
      screen.getByRole("menuitem", { name: "Share (finish the layout first)" })
    ).toHaveAttribute("aria-disabled", "true")
  })
})
