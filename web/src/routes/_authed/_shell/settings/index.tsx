import {
  createFileRoute,
  useLocation,
  useRouteContext,
} from "@tanstack/react-router"

import { useServerOffers } from "@/api/me"
import { PageHeader } from "@/components/page-header"
import { edition } from "@/edition"
import { useDocumentTitle } from "@/lib/document-title"
import { GrafanaSettings } from "@/settings/grafana/grafana-settings"
import { ModelsSettings } from "@/settings/models/models-settings"
import { OutboundAccessSection } from "@/settings/outbound-access-card"
import {
  sectionNotice,
  selectedSection,
  settingsGroups,
  settingsPanel,
  type SectionNotice,
  type SettingsPanel,
  type SettingsSection,
  type SettingsSectionId,
} from "@/settings/sections"
import { AboutSection } from "@/settings/about-section"
import { GeneralSection } from "@/settings/workspace-section"
import { NotificationsSettings } from "@/settings/notifications/notifications-settings"
import { SettingsNav, SettingsSectionSelect } from "@/settings/settings-nav"
import { SignInSection } from "@/settings/sign-in-section"
import { WebhooksSettings } from "@/settings/webhooks/webhooks-settings"

type SettingsSearch = {
  connection?: string | undefined
  sync?: string | undefined
  panel?: string | undefined
  webhook?: string | undefined
}

function optionalText(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined
}

export const Route = createFileRoute("/_authed/_shell/settings/")({
  staticData: { crumbs: [{ label: "Settings" }] },
  validateSearch: (search: Record<string, unknown>): SettingsSearch => ({
    connection: optionalText(search.connection),
    sync: optionalText(search.sync),
    panel: optionalText(search.panel),
    webhook: optionalText(search.webhook),
  }),
  component: SettingsPage,
})

function noticeText({ hash, reason }: SectionNotice): string {
  switch (reason) {
    case "admin-only":
      return "Only Admins can open that section."
    case "turned-off":
      return "That section is turned off for this workspace."
    case "unknown":
      return `Settings has no section named "${hash.slice(0, 40)}".`
  }
}

function SettingsPage() {
  useDocumentTitle("Settings - Observebase")
  const { principal } = useRouteContext({ from: "/_authed" })
  const hash = useLocation({ select: (location) => location.hash })
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const offers = useServerOffers()
  const added = edition.settingsSections?.filter((s) => s.shownTo(principal))
  const groups = settingsGroups(principal.role, offers, added)
  const section = selectedSection(groups, hash)
  const selected = section.id
  const panel = settingsPanel(selected, search)
  const notice = sectionNotice(principal.role, offers, hash, added)

  function onPanel(next: SettingsPanel | null) {
    void navigate({
      hash: selected,
      search: (prev) => ({
        ...prev,
        panel: next?.kind,
        webhook: next?.kind === "webhook-edit" ? next.webhookId : undefined,
      }),
      replace: true,
    })
  }

  return (
    <>
      <PageHeader title="Settings" />
      <div className="mx-auto flex w-full max-w-[1080px] items-start gap-8">
        <SettingsNav groups={groups} selected={selected} />
        <div className="flex min-w-0 flex-1 flex-col gap-4">
          <SettingsSectionSelect groups={groups} selected={selected} />
          {notice ? (
            <p role="status" className="text-13 text-muted-foreground">
              {noticeText(notice)} Showing {section.label}.
            </p>
          ) : null}
          <SelectedSection section={section} panel={panel} onPanel={onPanel} />
        </div>
      </div>
    </>
  )
}

function SelectedSection({
  section,
  panel,
  onPanel,
}: {
  section: SettingsSection
  panel: SettingsPanel | null
  onPanel: (panel: SettingsPanel | null) => void
}) {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  if ("Component" in section) return <section.Component />
  switch (section.id) {
    case "general":
      return <GeneralSection />
    case "about":
      return <AboutSection />
    case "sign-in":
      return <SignInSection />
    case "outbound-access":
      return <OutboundAccessSection />
    case "grafana":
      return (
        <GrafanaSettings
          running={
            search.connection !== undefined && search.sync !== undefined
              ? { connectionId: search.connection, syncId: search.sync }
              : null
          }
          onStarted={(connectionId, syncId) =>
            void navigate({
              search: {
                connection: connectionId,
                sync: syncId,
                panel: undefined,
                webhook: undefined,
              },
              hash: "grafana" satisfies SettingsSectionId,
            })
          }
          panelOpen={panel?.kind === "grafana-add"}
          onPanel={onPanel}
        />
      )
    case "agents-and-models":
      return (
        <ModelsSettings
          panelOpen={panel?.kind === "model-provider-add"}
          onPanel={onPanel}
        />
      )
    case "webhooks":
      return <WebhooksSettings panel={panel} onPanel={onPanel} />
    case "notifications":
      return <NotificationsSettings />
  }
}
