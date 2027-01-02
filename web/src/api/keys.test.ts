import { describe, expect, it } from "vitest"

import * as keys from "./keys"

describe("query keys", () => {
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
