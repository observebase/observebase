import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  entriesForPut,
  entryKey,
  levelOptions,
  parseGrantee,
  type Entry,
} from "./grants"
import { countText, groupByFolder } from "./group-by-folder"
import { moveChoices, moveLabel } from "./move-targets"

const ada: Entry = {
  kind: "user",
  user: { id: "u1", name: "Ada", email: "Ada@Example.com", role: "viewer" },
  level: "view",
}
const sre: Entry = {
  kind: "group",
  group: "sre",
  member_count: 3,
  level: "edit",
}

describe("parseGrantee", () => {
  it.each([
    ["", { error: "Enter an email or a group name." }],
    ["  ", { error: "Enter an email or a group name." }],
    [
      "@example.com",
      { error: "Enter a full email address, like name@example.com." },
    ],
    ["ada@", { error: "Enter a full email address, like name@example.com." }],
    [" Ada@Example.com ", { email: "ada@example.com" }],
    ["platform team", { group: "platform team" }],
    ["x".repeat(257), { error: "A group name can be at most 256 bytes." }],
    [
      "bad\u0007group",
      { error: "A group name cannot contain control characters." },
    ],
  ])("reads %j as %j", (text, grantee) => {
    expect(parseGrantee(text)).toEqual(grantee)
  })
})

describe("entriesForPut", () => {
  it("sends a user group back by its id, not its name", () => {
    const onCall = { ...sre, team_id: "t1" }
    expect(
      entriesForPut([onCall, sre], {
        kind: "setLevel",
        entry: onCall,
        level: "view",
      })
    ).toEqual([
      { team_id: "t1", level: "view" },
      { group: "sre", level: "edit" },
    ])
  })

  it("adds a new grantee after the existing entries", () => {
    expect(
      entriesForPut([ada, sre], {
        kind: "add",
        grantee: { group: "ops" },
        level: "comment",
      })
    ).toEqual([
      { user_id: "u1", level: "view" },
      { group: "sre", level: "edit" },
      { group: "ops", level: "comment" },
    ])
  })

  it("changes the level of a grantee that is already listed, matching emails in any case", () => {
    expect(
      entriesForPut([ada, sre], {
        kind: "add",
        grantee: { email: "ada@example.com" },
        level: "edit",
      })
    ).toEqual([
      { user_id: "u1", level: "edit" },
      { group: "sre", level: "edit" },
    ])
    expect(
      entriesForPut([ada, sre], {
        kind: "add",
        grantee: { group: "sre" },
        level: "admin",
      })
    ).toEqual([
      { user_id: "u1", level: "view" },
      { group: "sre", level: "admin" },
    ])
  })

  it("sets a level, removes an entry and clears the list", () => {
    expect(
      entriesForPut([ada, sre], { kind: "setLevel", entry: sre, level: "view" })
    ).toEqual([
      { user_id: "u1", level: "view" },
      { group: "sre", level: "view" },
    ])
    expect(entriesForPut([ada, sre], { kind: "remove", entry: ada })).toEqual([
      { group: "sre", level: "edit" },
    ])
    expect(entriesForPut([ada, sre], { kind: "clear" })).toEqual([])
  })

  it("keys entries by user id or group name", () => {
    expect(entryKey(ada)).toBe("user:u1")
    expect(entryKey(sre)).toBe("group:sre")
    expect(entryKey({ ...sre, team_id: "t1" })).toBe("team:t1")
    expect(entryKey({ kind: "group", level: "view" })).toBe("group:")
  })
})

describe("levelOptions", () => {
  it.each([
    ["viewer", [null, null, null, null]],
    [
      "editor",
      [
        "An Editor always edits folders they can see.",
        "An Editor always edits folders they can see.",
        null,
        null,
      ],
    ],
    [
      "admin",
      [
        "Admins manage every folder.",
        "Admins manage every folder.",
        "Admins manage every folder.",
        null,
      ],
    ],
  ] as const)("disables the levels a %s already has", (role, reasons) => {
    const entry: Entry = {
      kind: "user",
      user: { id: "u", name: "", email: "", role },
      level: "admin",
    }
    expect(levelOptions(entry).map((option) => option.disabledReason)).toEqual(
      reasons
    )
  })

  it("offers every level to a group or a new grantee", () => {
    expect(
      levelOptions({ group: "ops" }).map((option) => option.level)
    ).toEqual(["view", "comment", "edit", "admin"])
    expect(
      levelOptions(sre).every((option) => option.disabledReason === null)
    ).toBe(true)
  })
})

describe("folder helpers", () => {
  const general = fixture(componentSchemas.Folder, {
    id: "f1",
    title: "General",
    allowed_actions: ["move_into"],
  })
  const locked = fixture(componentSchemas.Folder, {
    id: "f2",
    title: "Locked",
    allowed_actions: [],
  })
  const team = fixture(componentSchemas.Folder, {
    id: "f3",
    title: "Team",
    allowed_actions: ["create_in", "move_into"],
  })

  it("groups items under their folders in folder order and drops empty folders", () => {
    const groups = groupByFolder(
      [general, locked, team],
      [
        { id: "a", folder: "f3" },
        { id: "b", folder: "f1" },
        { id: "c", folder: "f3" },
      ],
      (item) => item.folder
    )
    expect(
      groups.map((group) => [group.folder.id, group.rows.map((row) => row.id)])
    ).toEqual([
      ["f1", ["b"]],
      ["f3", ["a", "c"]],
    ])
  })

  it("counts in words", () => {
    expect(countText(1, "dashboard", "dashboards")).toBe("1 dashboard")
    expect(countText(0, "dashboard", "dashboards")).toBe("0 dashboards")
  })

  it("offers to move into folders that allow it, plus the current one", () => {
    expect(
      moveChoices([general, locked, team], "f2").map((folder) => folder.id)
    ).toEqual(["f1", "f2", "f3"])
    expect(
      moveChoices([general, locked, team], null).map((folder) => folder.id)
    ).toEqual(["f1", "f3"])
    expect(moveLabel(true)).toBe("Publish to folder")
    expect(moveLabel(false)).toBe("Move to folder")
  })
})
