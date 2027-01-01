import { useRef, type ReactNode, type Ref } from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { formatDateTime } from "@/lib/time"
import {
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"

import {
  browsersQuery,
  commandLinesQuery,
  useSignOutBrowser,
  useSignOutCommandLine,
  useSignOutOtherBrowsers,
  type BrowserSignIn,
  type CommandLineSignIn,
} from "./queries"

export function SignInsSection() {
  return (
    <SettingsSection title="Where you're signed in">
      <BrowsersCard />
      <CommandLinesCard />
    </SettingsSection>
  )
}

function BrowsersCard() {
  const browsers = useQuery(browsersQuery())
  const signOut = useSignOutBrowser()
  const signOutOthers = useSignOutOtherBrowsers()
  const list = useRef<HTMLUListElement>(null)
  const focusList = () => list.current?.focus()
  const others = browsers.data?.sessions.filter((one) => !one.current) ?? []
  return (
    <SettingsCard
      title="Browsers"
      action={
        others.length < 2 ? undefined : (
          <Button
            variant="outline"
            size="sm"
            disabled={signOutOthers.isPending}
            focusableWhenDisabled
            onClick={() =>
              signOutOthers.mutate(undefined, { onSuccess: focusList })
            }
          >
            Sign out all others
          </Button>
        )
      }
    >
      <SignIns
        listRef={list}
        query={browsers}
        what="your browsers"
        none="No browsers."
      >
        {(signIn: BrowserSignIn) => (
          <SignInRow
            key={signIn.id}
            name={signIn.current ? "This browser" : "Another browser"}
            signIn={signIn}
            busy={signOut.isPending && signOut.variables === signIn.id}
            onSignOut={
              signIn.current
                ? undefined
                : () => signOut.mutate(signIn.id, { onSuccess: focusList })
            }
          />
        )}
      </SignIns>
    </SettingsCard>
  )
}

const accessLabels: Record<CommandLineSignIn["access"], string> = {
  read: "can only read",
  write: "can read and write",
}

function CommandLinesCard() {
  const commandLines = useQuery(commandLinesQuery())
  const signOut = useSignOutCommandLine()
  const list = useRef<HTMLUListElement>(null)
  return (
    <SettingsCard title="Command line">
      <SignIns
        listRef={list}
        query={commandLines}
        what="your command line sign-ins"
        none="The observebase command is not signed in anywhere."
      >
        {(signIn: CommandLineSignIn) => (
          <SignInRow
            key={signIn.id}
            name={signIn.label ?? "Unnamed computer"}
            detail={accessLabels[signIn.access]}
            signIn={signIn}
            busy={signOut.isPending && signOut.variables === signIn.id}
            onSignOut={() =>
              signOut.mutate(signIn.id, {
                onSuccess: () => list.current?.focus(),
              })
            }
          />
        )}
      </SignIns>
    </SettingsCard>
  )
}

function SignIns<T>({
  listRef,
  query,
  what,
  none,
  children,
}: {
  listRef: Ref<HTMLUListElement>
  query: UseQueryResult<{ sessions: T[] }>
  what: string
  none: string
  children: (signIn: T) => ReactNode
}) {
  if (query.data === undefined) {
    return query.isError ? (
      <SettingsProblem
        title={couldNotLoad(what)}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <SettingsRow label="Signed in">
        <Skeleton className="h-4 w-32" />
      </SettingsRow>
    )
  }
  if (query.data.sessions.length === 0) {
    return (
      <p className="border-t px-4 py-3 text-13 text-muted-foreground">{none}</p>
    )
  }
  return (
    <ul
      ref={listRef}
      tabIndex={-1}
      aria-label="Signed in"
      className="divide-y outline-none"
    >
      {query.data.sessions.map(children)}
    </ul>
  )
}

function SignInRow({
  name,
  detail,
  signIn,
  busy,
  onSignOut,
}: {
  name: string
  detail?: string
  signIn: { created_at: string; expires_at: string }
  busy: boolean
  onSignOut: (() => void) | undefined
}) {
  const since = formatDateTime(signIn.created_at)
  return (
    <li className="flex min-h-11 flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-2.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-13 font-medium wrap-anywhere">{name}</span>
        <span className="text-xs text-muted-foreground">
          Signed in {since}, until {formatDateTime(signIn.expires_at)}
          {detail === undefined ? null : `, ${detail}`}
        </span>
      </div>
      {onSignOut === undefined ? null : (
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          focusableWhenDisabled
          aria-label={`Sign out ${name}, signed in ${since}`}
          onClick={onSignOut}
        >
          Sign out
        </Button>
      )}
    </li>
  )
}
