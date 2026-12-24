import { useEffect, useRef } from "react"

import { CopyButton } from "@/components/copy-button"
import { Button } from "@/components/ui/button"
import { SettingsCard } from "@/settings/settings-card"

type Props = { webhookName: string; secret: string; onDone: () => void }

export function SecretReveal({ webhookName, secret, onDone }: Props) {
  const done = useRef<HTMLButtonElement>(null)
  useEffect(() => done.current?.focus(), [])
  return (
    <SettingsCard title={`Signing secret for ${webhookName}`}>
      <div className="flex flex-col gap-3 px-4 py-3">
        <span className="text-xs text-muted-foreground">Shown once</span>
        <div className="flex items-center gap-2">
          <code
            data-testid="webhook-secret"
            className="min-w-0 flex-1 rounded-control border bg-muted px-2.5 py-1.5 font-mono text-xs break-all select-all"
          >
            {secret}
          </code>
          <CopyButton
            text={secret}
            label="Copy signing secret"
            size="icon-sm"
          />
        </div>
        <div>
          <Button ref={done} variant="outline" onClick={onDone}>
            I have copied it
          </Button>
        </div>
      </div>
    </SettingsCard>
  )
}
