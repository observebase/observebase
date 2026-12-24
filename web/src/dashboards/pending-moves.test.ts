import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { listWithMoves } from "./pending-moves"

const payments = fixture(componentSchemas.Folder, {
  id: "f1",
  title: "Payments",
  dashboard_count: 2,
})
const search = fixture(componentSchemas.Folder, {
  id: "f2",
  title: "Search",
  dashboard_count: 1,
})
const folders = [payments, search]

function dashboard(id: string, folder: typeof payments) {
  return fixture(componentSchemas.DashboardListItem, {
    id,
    folder: { id: folder.id, title: folder.title },
  })
}

const listed = [dashboard("d1", payments), dashboard("d2", payments)]

function shown(
  moves: Parameters<typeof listWithMoves>[2],
  onlyFolder?: string
) {
  const list = listWithMoves(listed, folders, moves, onlyFolder)
  return {
    rows: list.dashboards.map((row) => `${row.id} in ${row.folder.title}`),
    counts: list.folders?.map((folder) => folder.dashboard_count),
    left: list.left,
  }
}

describe("listWithMoves", () => {
  it("returns the list itself when nothing is moving", () => {
    expect(listWithMoves(listed, folders, [], undefined)).toEqual({
      dashboards: listed,
      folders,
      left: 0,
    })
  })

  it("puts a moving dashboard in its new folder and counts it there", () => {
    expect(shown([{ id: "d1", folderId: "f2" }])).toEqual({
      rows: ["d1 in Search", "d2 in Payments"],
      counts: [1, 2],
      left: 0,
    })
  })

  it("follows the last of several moves", () => {
    expect(
      shown([
        { id: "d1", folderId: "f2" },
        { id: "d1", folderId: "f1" },
      ])
    ).toEqual({
      rows: ["d1 in Payments", "d2 in Payments"],
      counts: [2, 1],
      left: 0,
    })
  })

  it("takes a moving dashboard out of a list of its old folder", () => {
    expect(shown([{ id: "d1", folderId: "f2" }], "f1")).toEqual({
      rows: ["d2 in Payments"],
      counts: [1, 2],
      left: 1,
    })
  })

  it("leaves a move to a folder it does not know where it is", () => {
    expect(shown([{ id: "d1", folderId: "f9" }]).counts).toEqual([2, 1])
  })
})
