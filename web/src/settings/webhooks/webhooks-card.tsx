import { useMemo, useState, type ReactElement } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { EllipsisIcon, LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { webhookKeys } from "@/api/keys"
import { RelativeTime, useNow } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

import { DeliveriesList } from "./deliveries-list"
import { eventTypeSummary } from "./event-types"
import { useTestWebhook, useUpdateWebhook, type Webhook } from "./queries"
import { deliverySummary, webhookStatus } from "./status"
import { WebhookConfirm, type Confirming } from "./webhook-confirm"
import { formatLabels, webhookProblemText } from "./webhook-problems"

function webhookId(webhook: Webhook): string {
  return webhook.id
}

type Props = {
  webhooks: Webhook[]
  pollMs: number
  pager: ReactElement
  editingId: string | null
  meId: string
  onEdit: (webhookId: string) => void
  onSecret: (webhookName: string, secret: string) => void
}

function NextAttempt({ iso }: { iso: string }) {
  const now = useNow()
  if (Date.parse(iso) <= now) return <>next attempt is due now</>
  return (
    <>
      next attempt <RelativeTime iso={iso} />
    </>
  )
}

export function WebhooksCard({
  webhooks,
  pollMs,
  pager,
  editingId,
  meId,
  onEdit,
  onSecret,
}: Props) {
  const test = useTestWebhook()
  const update = useUpdateWebhook()
  const queryClient = useQueryClient()
  const [confirming, setConfirming] = useState<Confirming | null>(null)
  const [viewing, setViewing] = useState<string | null>(null)
  const openDetail = useMemo(
    () => new Set(viewing === null ? [] : [viewing]),
    [viewing]
  )

  function runTest(webhook: Webhook) {
    test.mutate(webhook.id, {
      onSuccess: ({ delivery }) => {
        const text = `${webhook.name}: ${deliverySummary(delivery)}`
        if (delivery.outcome === "delivered") toast.success(text)
        else toast.error(text)
      },
      onError: (error) => toast.error(webhookProblemText(error)),
    })
  }

  function toggleEnabled(webhook: Webhook) {
    update.mutate(
      { id: webhook.id, body: { enabled: !webhook.enabled } },
      { onError: (error) => toast.error(webhookProblemText(error)) }
    )
  }

  function toggleAttempts(webhook: Webhook, open: boolean) {
    setViewing(open ? null : webhook.id)
    void queryClient.invalidateQueries({ queryKey: webhookKeys.pages() })
  }

  const columns: DataGridColumn<Webhook>[] = [
    {
      id: "name",
      header: "Name",
      minWidth: 130,
      autoHeight: true,
      cell: (webhook) => (
        <div className="py-2 font-medium wrap-anywhere">
          {webhook.name}
          <span className="block text-xs font-normal text-muted-foreground">
            Owner: {webhook.owner.label}
          </span>
        </div>
      ),
    },
    {
      id: "address",
      header: "Address",
      minWidth: 150,
      flex: 1.5,
      autoHeight: true,
      cell: (webhook) => (
        <div className="py-2 text-xs wrap-anywhere">
          <span className="font-mono">{webhook.url}</span>
          {webhook.format === "generic" ? null : (
            <span className="block text-muted-foreground">
              Sends {formatLabels[webhook.format]}
            </span>
          )}
        </div>
      ),
    },
    {
      id: "events",
      header: "Events",
      minWidth: 110,
      autoHeight: true,
      cell: (webhook) => (
        <span className="py-2 wrap-break-word">
          {eventTypeSummary(webhook.event_types)}
        </span>
      ),
    },
    {
      id: "status",
      header: "Status",
      minWidth: 120,
      autoHeight: true,
      cell: (webhook) => {
        const status = webhookStatus(webhook)
        return (
          <div className="flex flex-col gap-0.5 py-2">
            <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
            {status.detail === null ? null : (
              <span className="text-xs text-muted-foreground">
                {status.detail}
              </span>
            )}
            {status.waiting === null ? null : (
              <span className="text-xs text-muted-foreground">
                {status.waiting}
                {webhook.enabled ? (
                  <>
                    , <NextAttempt iso={webhook.next_attempt_at} />
                  </>
                ) : null}
              </span>
            )}
          </div>
        )
      },
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 200,
      cell: (webhook) => (
        <RowActions
          webhook={webhook}
          testing={test.isPending && test.variables === webhook.id}
          attemptsOpen={viewing === webhook.id}
          owned={webhook.owner.id === meId}
          onTest={() => runTest(webhook)}
          onToggleAttempts={() =>
            toggleAttempts(webhook, viewing === webhook.id)
          }
          onEdit={() => onEdit(webhook.id)}
          onToggleEnabled={() => toggleEnabled(webhook)}
          onConfirm={(kind) => setConfirming({ kind, webhook })}
        />
      ),
    },
  ]

  return (
    <>
      <DataGrid
        label="Webhooks"
        rows={webhooks}
        columns={columns}
        rowId={webhookId}
        highlightedRowId={editingId}
        detail={{
          open: openDetail,
          render: (webhook) => (
            <DeliveriesList webhookId={webhook.id} pollMs={pollMs} />
          ),
        }}
        bare
        className="border-t"
        pager={pager}
      />
      <WebhookConfirm
        confirming={confirming}
        onClose={() => setConfirming(null)}
        onSecret={onSecret}
      />
    </>
  )
}

function RowActions({
  webhook,
  testing,
  attemptsOpen,
  owned,
  onTest,
  onToggleAttempts,
  onEdit,
  onToggleEnabled,
  onConfirm,
}: {
  webhook: Webhook
  testing: boolean
  attemptsOpen: boolean
  owned: boolean
  onTest: () => void
  onToggleAttempts: () => void
  onEdit: () => void
  onToggleEnabled: () => void
  onConfirm: (kind: Confirming["kind"]) => void
}) {
  return (
    <div className="flex justify-end gap-2">
      <Button
        variant="outline"
        size="sm"
        className="narrow:h-11"
        disabled={testing}
        focusableWhenDisabled
        aria-busy={testing}
        aria-label={`Test ${webhook.name}`}
        onClick={onTest}
      >
        {testing ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Test
      </Button>
      <Button
        variant="outline"
        size="sm"
        className="narrow:h-11"
        aria-expanded={attemptsOpen}
        aria-label={`Attempts of ${webhook.name}`}
        onClick={onToggleAttempts}
      >
        Attempts
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              size="icon-sm"
              className="narrow:size-11"
              aria-label={`More for ${webhook.name}`}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onClick={onEdit}>Edit</DropdownMenuItem>
          <DropdownMenuItem onClick={onToggleEnabled}>
            {webhook.enabled ? "Disable" : "Enable"}
          </DropdownMenuItem>
          {webhook.enabled && webhook.consecutive_failures > 0 ? (
            <DropdownMenuItem onClick={() => onConfirm("skip")}>
              Skip stuck event
            </DropdownMenuItem>
          ) : null}
          {owned ? null : (
            <DropdownMenuItem onClick={() => onConfirm("own")}>
              Make me the owner
            </DropdownMenuItem>
          )}
          <DropdownMenuItem onClick={() => onConfirm("rotate")}>
            Rotate secret
          </DropdownMenuItem>
          <DropdownMenuItem
            variant="destructive"
            onClick={() => onConfirm("delete")}
          >
            Delete
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}
