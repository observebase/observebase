import { describe, expect, it } from "vitest"

import { isRecord } from "@/lib/parse"

import * as keys from "./keys"

const families = Object.entries(keys).flatMap(([name, family]) =>
  name.endsWith("Keys") && isRecord(family) ? [[name, family] as const] : []
)

describe("query keys", () => {
  it.each(families)(
    "every %s key starts with its namespace and is the same for the same arguments",
    (_, family) => {
      for (const [name, build] of Object.entries(family)) {
        const key: unknown =
          typeof build === "function"
            ? (build as (...args: unknown[]) => unknown)(
                "a",
                1,
                "c",
                { d: 1 },
                5
              )
            : build
        expect(Array.isArray(key), name).toBe(true)
        const parts = key as unknown[]
        expect(typeof parts[0], name).toBe("string")
        if (typeof build === "function") {
          expect(
            (build as (...args: unknown[]) => unknown)("a", 1, "c", { d: 1 }, 5)
          ).toEqual(key)
        }
      }
    }
  )

  it("nests narrower keys under the keys that invalidate them", () => {
    const under = (key: readonly unknown[], prefix: readonly unknown[]) =>
      expect(key.slice(0, prefix.length)).toEqual(prefix)
    under(keys.dashboardKeys.filtered({}, 1, 50), keys.dashboardKeys.list())
    under(keys.dashboardKeys.inFolder("f1"), keys.dashboardKeys.list())
    under(keys.dashboardKeys.version("d1", 2), keys.dashboardKeys.one("d1"))
    under(keys.dashboardKeys.one("d1"), keys.dashboardKeys.all)
    under(keys.chatKeys.list({}, 1, 20), keys.chatKeys.lists())
    under(keys.chatKeys.detail("c1"), keys.observebaseKeys.mineAll())
    under(keys.folderKeys.permissions("f1"), keys.folderKeys.detail("f1"))
    under(keys.serviceAccountKeys.keys("s1"), keys.serviceAccountKeys.all)
    under(keys.userKeys.page(2, 50), keys.userKeys.list())
    under(keys.userKeys.invitesPage(2, 50), keys.userKeys.invites())
    under(keys.userKeys.invites(), keys.userKeys.all)
    under(
      keys.installKeys.membersPage("w1", 2, 50),
      keys.installKeys.members("w1")
    )
    under(keys.customAgentKeys.every(), keys.customAgentKeys.list())
    under(keys.agentKeys.listPage({ kind: "mcp" }, 2, 50), keys.agentKeys.all)
    under(
      keys.savedSearchKeys.page({ kind: "logs" }, 2, 50),
      keys.savedSearchKeys.all
    )
    under(
      keys.webhookKeys.deliveriesPage("w1", 2, 50),
      keys.webhookKeys.deliveries("w1")
    )
  })
})
