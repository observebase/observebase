import type { RefObject } from "react"
import { Link, useRouteContext } from "@tanstack/react-router"

import { roleAtLeast } from "@/lib/roles"
import { apiBase } from "@/lib/workspace-base"
import { CodeSnippet } from "@/service-accounts/code-snippet"
import { SidePanel } from "@/shell/side-panel"

import { alertmanagerConfig } from "./alert-view"

type Props = {
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}

export function AlertSetupPanel({ onClose, trigger }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return (
    <SidePanel title="Connect Alertmanager" trigger={trigger} onClose={onClose}>
      <ol className="flex list-decimal flex-col gap-4 pl-5 text-13">
        <li>
          {roleAtLeast(principal.role, "admin") ? (
            <>
              On{" "}
              <Link to="/keys" className="underline underline-offset-4">
                API keys
              </Link>
              , create a service account with the Commenter role and a key for
              it.
            </>
          ) : (
            "Ask an Admin for the key of a service account with the Commenter role."
          )}
        </li>
        <li>Save the key in a file that Alertmanager can read.</li>
        <li className="[&>div]:mt-2">
          Add this receiver to the Alertmanager configuration, and route alerts
          to it.
          <CodeSnippet
            code={alertmanagerConfig(`${location.origin}${apiBase}/alerts`)}
            label="Alertmanager configuration"
          />
        </li>
      </ol>
      <p className="mt-4 text-13 text-muted-foreground">
        Any tool that can send the same JSON as Alertmanager works too.
      </p>
    </SidePanel>
  )
}
