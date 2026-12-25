import { entryKey, levelLabels, type Entry } from "@/folders/grants"
import type { components } from "@/api/schema.gen"
import type { Folder, FolderPermissions } from "@/folders/queries"

type Author = components["schemas"]["Author"]

export type AccessRow = {
  key: string
  name: string
  detail: string
  level: string
  user: boolean
}

const instanceAdmins: AccessRow = {
  key: "instance-admins",
  name: "Instance admins",
  detail: "Always have access",
  level: levelLabels.admin,
  user: false,
}

const everyone: AccessRow = {
  key: "everyone",
  name: "Everyone, by role",
  detail: "Viewers view, Commenters comment, Editors edit",
  level: "",
  user: false,
}

function usersText(count: number): string {
  return `${count} ${count === 1 ? "user" : "users"}`
}

function entryRow(
  entry: Entry,
  meId: string,
  providerName: string | null
): AccessRow {
  if (entry.kind === "user" && entry.user !== undefined) {
    const { id, name, email } = entry.user
    return {
      key: `user:${id}`,
      name,
      detail: id === meId ? `${email}, you` : email,
      level: levelLabels[entry.level],
      user: true,
    }
  }
  const group = entry.group ?? ""
  const source =
    entry.team_id !== undefined
      ? "User group"
      : providerName
        ? `Group from ${providerName}`
        : "Group"
  return {
    key: entryKey(entry),
    name: group,
    detail: `${source}, ${usersText(entry.member_count ?? 0)}`,
    level: levelLabels[entry.level],
    user: false,
  }
}

function creatorRow(creator: Author, meId: string): AccessRow {
  return {
    key: `creator:${creator.kind}:${creator.id}`,
    name: creator.name,
    detail:
      creator.id === meId ? "Created this folder, you" : "Created this folder",
    level: levelLabels.admin,
    user: creator.kind === "user",
  }
}

function isListed(entries: Entry[], creator: Author): boolean {
  return (
    creator.kind === "user" &&
    entries.some((entry) => entry.user?.id === creator.id)
  )
}

export function accessRows(
  folder: Folder,
  permissions: FolderPermissions,
  me: { id: string },
  providerName: string | null
): AccessRow[] {
  if (!permissions.restricted) return [everyone, instanceAdmins]
  if (permissions.admins_only) return [instanceAdmins]
  const rows = permissions.entries.map((entry) =>
    entryRow(entry, me.id, providerName)
  )
  const creator = folder.created_by
  if (creator !== null && !isListed(permissions.entries, creator)) {
    rows.push(creatorRow(creator, me.id))
  }
  rows.push(instanceAdmins)
  return rows
}

export function canManageAccess(
  folder: { general: boolean },
  canManage: boolean
): boolean {
  return canManage && !folder.general
}

export function manageNote(
  folder: { title: string; general: boolean },
  offersPublicLinks: boolean
): string {
  if (folder.general) {
    const open =
      "General is open to everyone, so it has no access list to change."
    return offersPublicLinks
      ? `${open} Only Admins create public links there.`
      : open
  }
  const add = `Only users who manage ${folder.title} can add users to it`
  return offersPublicLinks ? `${add} or create public links.` : `${add}.`
}
