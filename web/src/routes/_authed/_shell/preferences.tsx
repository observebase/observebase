import { createFileRoute } from "@tanstack/react-router"

import { useServerOffers } from "@/api/me"
import { PageHeader } from "@/components/page-header"
import { ConnectedAgentsSection } from "@/connected-agents/connected-agents-card"
import { useDocumentTitle } from "@/lib/document-title"
import { AppearanceSection } from "@/settings/appearance-card"
import { HomeDashboardSection } from "@/settings/home-dashboard-section"
import { SignInsSection } from "@/sign-ins/sign-ins-section"

export const Route = createFileRoute("/_authed/_shell/preferences")({
  staticData: { crumbs: [{ label: "Preferences" }] },
  component: PreferencesPage,
})

function PreferencesPage() {
  useDocumentTitle("Preferences - Observebase")
  const offersMcp = useServerOffers().mcp_server
  return (
    <>
      <PageHeader title="Preferences" />
      <div className="mx-auto flex w-full max-w-[860px] flex-col gap-10">
        <div id="appearance" className="scroll-mt-4">
          <AppearanceSection />
        </div>
        <div id="home-dashboard" className="scroll-mt-4">
          <HomeDashboardSection />
        </div>
        {offersMcp ? (
          <div id="connected-agents" className="scroll-mt-4">
            <ConnectedAgentsSection />
          </div>
        ) : null}
        <div id="sign-ins" className="scroll-mt-4">
          <SignInsSection />
        </div>
      </div>
    </>
  )
}
