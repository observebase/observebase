import type { ServerOffers } from "@/api/me"
import type { EditionSettingsSection } from "@/edition/slots"
import { roleAtLeast, type PrincipalRole } from "@/lib/roles"

export type SettingsSectionId =
  | "general"
  | "sign-in"
  | "outbound-access"
  | "agents-and-models"
  | "grafana"
  | "webhooks"
  | "notifications"
  | "about"

type CoreSection = { id: SettingsSectionId; label: string }

export type SettingsSection = CoreSection | EditionSettingsSection

export type SettingsGroup = {
  label: string | null
  sections: readonly SettingsSection[]
}

export type SettingsPanel =
  | { kind: "grafana-add" }
  | { kind: "model-provider-add" }
  | { kind: "webhook-add" }
  | { kind: "webhook-edit"; webhookId: string }

const signIn: CoreSection = { id: "sign-in", label: "Sign-in" }
const outboundAccess: CoreSection = {
  id: "outbound-access",
  label: "Outbound access",
}
const aboutGroup: SettingsGroup = {
  label: null,
  sections: [{ id: "about", label: "About this server" }],
}

const memberGroups: readonly SettingsGroup[] = [
  { label: null, sections: [signIn] },
  aboutGroup,
]

const editorGroups: readonly SettingsGroup[] = [
  { label: null, sections: [signIn, outboundAccess] },
  aboutGroup,
]

const auditorGroups: readonly SettingsGroup[] = [
  {
    label: null,
    sections: [{ id: "general", label: "General" }, signIn, outboundAccess],
  },
  aboutGroup,
]

const adminGroups: readonly SettingsGroup[] = [
  {
    label: null,
    sections: [
      { id: "general", label: "General" },
      signIn,
      { id: "agents-and-models", label: "Agents and models" },
      outboundAccess,
    ],
  },
  {
    label: "Integrations",
    sections: [
      { id: "grafana", label: "Grafana" },
      { id: "webhooks", label: "Webhooks" },
      { id: "notifications", label: "Notifications" },
    ],
  },
  aboutGroup,
]

function groupsOf(role: PrincipalRole): readonly SettingsGroup[] {
  if (role === "auditor") return auditorGroups
  if (roleAtLeast(role, "admin")) return adminGroups
  return roleAtLeast(role, "editor") ? editorGroups : memberGroups
}

type SectionOffers = Pick<ServerOffers, "builtin_agent" | "webhooks">

export function settingsGroups(
  role: PrincipalRole,
  offers: SectionOffers,
  added: readonly EditionSettingsSection[] = []
): readonly SettingsGroup[] {
  const groups = groupsOf(role).map((group) => ({
    ...group,
    sections: group.sections
      .filter((section) => section.id !== "webhooks" || offers.webhooks)
      .map((section) =>
        section.id === "agents-and-models" && !offers.builtin_agent
          ? { ...section, label: "Agents" }
          : section
      ),
  }))
  if (added.length === 0) return groups
  return [
    ...groups.slice(0, -1),
    { label: null, sections: added },
    ...groups.slice(-1),
  ]
}

function sectionsOf(groups: readonly SettingsGroup[]) {
  return groups.flatMap((group) => group.sections)
}

export function selectedSection(
  groups: readonly SettingsGroup[],
  hash: string
): SettingsSection {
  const sections = sectionsOf(groups)
  return (
    sections.find((section) => section.id === hash) ?? sections[0] ?? signIn
  )
}

export type SectionNotice = {
  hash: string
  reason: "turned-off" | "admin-only" | "unknown"
}

export function sectionNotice(
  role: PrincipalRole,
  offers: SectionOffers,
  hash: string,
  added: readonly EditionSettingsSection[] = []
): SectionNotice | null {
  if (hash === "") return null
  const known = (list: readonly SettingsGroup[]) =>
    sectionsOf(list).some((section) => section.id === hash)
  if (known(settingsGroups(role, offers, added))) return null
  if (known(groupsOf(role))) return { hash, reason: "turned-off" }
  return { hash, reason: known(adminGroups) ? "admin-only" : "unknown" }
}

export function settingsPanel(
  section: string,
  search: { panel?: string | undefined; webhook?: string | undefined }
): SettingsPanel | null {
  if (section === "grafana" && search.panel === "grafana-add") {
    return { kind: "grafana-add" }
  }
  if (
    section === "agents-and-models" &&
    search.panel === "model-provider-add"
  ) {
    return { kind: "model-provider-add" }
  }
  if (section !== "webhooks") return null
  if (search.panel === "webhook-add") return { kind: "webhook-add" }
  if (
    search.panel === "webhook-edit" &&
    search.webhook !== undefined &&
    search.webhook !== ""
  ) {
    return { kind: "webhook-edit", webhookId: search.webhook }
  }
  return null
}
