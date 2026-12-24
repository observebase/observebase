import { useRef, useState } from "react"
import { useRouteContext } from "@tanstack/react-router"
import { PlusIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { ScopeBar } from "@/scope/scope-bar"
import { draftOf } from "@/scope/scope"
import { ComposerDock } from "@/components/composer-dock"
import { Button } from "@/components/ui/button"
import { DatasourcePanel } from "@/datasources/datasource-panel"
import { useDatasources } from "@/datasources/queries"
import { useDocumentTitle } from "@/lib/document-title"
import { roleAtLeast } from "@/lib/roles"
import { agentZone } from "@/lib/preferences"
import { RecentChats } from "@/chat/recent-chats"
import { TopRowActions } from "@/shell/top-row-actions"

import { QueryBox } from "./query-box"
import { SignalComposer } from "./signal-composer"
import {
  signalSources,
  signalSourceTypes,
  signalText,
  type Signal,
} from "./signal"

const noSources = {
  logs: "No log sources",
  traces: "No trace sources",
  metrics: "No metric sources",
} as const

function AddSource({ signal }: { signal: Signal }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  return (
    <>
      <TopRowActions>
        <Button
          ref={trigger}
          variant="outline"
          className="order-first"
          onClick={() => setOpen(true)}
        >
          <PlusIcon aria-hidden="true" />
          Add a source
        </Button>
      </TopRowActions>
      {open ? (
        <DatasourcePanel
          target={{ mode: "create" }}
          types={signalSourceTypes[signal]}
          trigger={trigger}
          onClose={() => setOpen(false)}
          onPickMcp={() => setOpen(false)}
        />
      ) : null}
    </>
  )
}

export function SignalHome({ signal }: { signal: Signal }) {
  const text = signalText[signal]
  useDocumentTitle(`${text.name} - Observebase`)
  const { principal } = useRouteContext({ from: "/_authed" })
  const agentOn = useServerOffers().builtin_agent
  const datasources = useDatasources()
  const [scope, setScope] = useState(() => draftOf(null, agentZone(undefined)))
  const [attached, setAttached] = useState(true)
  const sources = signalSources(signal, datasources.data)
  const admin = roleAtLeast(principal.role, "admin")
  const none = datasources.data !== undefined && sources.length === 0
  return (
    <div className="flex min-h-full w-full flex-col items-center">
      {admin ? <AddSource signal={signal} /> : null}
      <div className="flex w-full max-w-[820px] flex-1 flex-col gap-7 pb-8 narrow:gap-5">
        <div className="-mt-1 narrow:-mt-[5px]">
          <ScopeBar
            value={scope}
            onChange={setScope}
            editable
            admin={admin}
            signal={signal}
          />
        </div>
        <div className="flex flex-col gap-1.5 pt-[38px] narrow:pt-3">
          <h1 className="text-[28px] font-semibold tracking-[-0.01em] narrow:text-[24px]">
            {text.heading}
          </h1>
        </div>
        {none ? (
          <div className="text-sm text-muted-foreground">
            <p>{noSources[signal]}</p>
            {admin ? null : <p>Only an Admin can add one.</p>}
          </div>
        ) : null}
        <RecentChats signal={signal} />
      </div>
      <ComposerDock>
        {agentOn ? (
          <SignalComposer
            signal={signal}
            scope={scope}
            attached={attached}
            onDetach={() => setAttached(false)}
            disabled={none}
          />
        ) : (
          <QueryBox signal={signal} sources={sources} scope={scope} />
        )}
      </ComposerDock>
    </div>
  )
}
