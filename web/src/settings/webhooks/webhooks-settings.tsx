import { useRef, useState } from "react"
import { useRouteContext } from "@tanstack/react-router"
import { PlusIcon } from "lucide-react"

import { ButtonPager } from "@/components/button-pager"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import type { SettingsPanel } from "@/settings/sections"
import { SettingsCard, SettingsProblem } from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"

import { SecretReveal } from "./secret-reveal"
import { webhookProblemText } from "./webhook-problems"
import { WebhookPanel, type WebhookPanelMode } from "./webhook-panel"
import { useWebhooksPage } from "./use-webhooks-page"
import { WebhooksCard } from "./webhooks-card"

type Revealed = { webhookName: string; secret: string }

type Props = {
  panel: SettingsPanel | null
  onPanel: (panel: SettingsPanel | null) => void
}

export function WebhooksSettings({ panel, onPanel }: Props) {
  const paging = useButtonPaging()
  const { query, pollMs } = useWebhooksPage(paging.page, paging.pageSize)
  const { principal } = useRouteContext({ from: "/_authed" })
  const [revealed, setRevealed] = useState<Revealed | null>(null)
  const addButton = useRef<HTMLButtonElement>(null)
  const editing =
    panel?.kind === "webhook-edit"
      ? query.data?.webhooks.find((webhook) => webhook.id === panel.webhookId)
      : undefined
  const panelMode: WebhookPanelMode | null =
    panel?.kind === "webhook-add"
      ? { kind: "add" }
      : editing === undefined
        ? null
        : { kind: "edit", webhook: editing }

  return (
    <SettingsSection
      title="Webhooks"
      action={
        <Button
          ref={addButton}
          variant={panelMode === null ? "default" : "outline"}
          className="narrow:h-11"
          onClick={() => onPanel({ kind: "webhook-add" })}
        >
          <PlusIcon aria-hidden="true" />
          Add webhook
        </Button>
      }
    >
      {revealed === null ? null : (
        <SecretReveal
          webhookName={revealed.webhookName}
          secret={revealed.secret}
          onDone={() => setRevealed(null)}
        />
      )}
      <SettingsCard title="Endpoints">
        {query.isError && query.data === undefined ? (
          <SettingsProblem
            title={couldNotLoad("the webhooks")}
            detail={webhookProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : query.data === undefined ? (
          <div className="border-t p-4">
            <Skeleton className="h-16 w-full" />
          </div>
        ) : query.data.total_count === 0 ? (
          <p className="border-t px-4 py-3 text-13 text-muted-foreground">
            No webhooks yet.
          </p>
        ) : (
          <WebhooksCard
            webhooks={query.data.webhooks}
            pollMs={pollMs}
            pager={
              <div className="px-4 pb-3">
                <ButtonPager
                  paging={paging}
                  total={query.data.total_count}
                  noun="webhooks"
                  busy={query.isFetching}
                />
              </div>
            }
            editingId={editing?.id ?? null}
            meId={principal.id}
            onEdit={(webhookId) => onPanel({ kind: "webhook-edit", webhookId })}
            onSecret={(webhookName, secret) =>
              setRevealed({ webhookName, secret })
            }
          />
        )}
      </SettingsCard>
      {panelMode === null ? null : (
        <WebhookPanel
          mode={panelMode}
          onClose={() => onPanel(null)}
          onCreated={setRevealed}
          trigger={addButton}
        />
      )}
    </SettingsSection>
  )
}
