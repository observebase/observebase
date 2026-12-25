import { useId } from "react"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { Checkbox } from "@/components/ui/checkbox"
import { Skeleton } from "@/components/ui/skeleton"
import type { Edition } from "@/edition/slots"
import { couldNotLoad } from "@/lib/copy"
import { teamsQuery } from "@/users/teams"

import { userGroupsQuery } from "./queries"

function sameIds(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((id) => b.includes(id))
}

export const UserGroupPicker: NonNullable<
  Edition["datasourceUserGroups"]
>["Picker"] = ({ uid, chosen, onChoose }) => {
  const labelId = useId()
  const saved = useQuery(userGroupsQuery(uid))
  const groups = useQuery({ ...teamsQuery(), enabled: saved.data !== null })
  if (saved.data === null) return null
  const failed = [saved, groups].find((query) => query.isError)
  return (
    <div
      role="group"
      aria-labelledby={labelId}
      className="flex flex-col gap-1.5"
    >
      <span id={labelId} className="text-13 font-medium">
        User groups that can also use it
      </span>
      {failed !== undefined ? (
        <LoadProblem
          title={couldNotLoad("the user groups")}
          detail={loadProblemText(failed.error)}
          retrying={failed.isFetching}
          onRetry={() => void failed.refetch()}
        />
      ) : saved.data === undefined || groups.data === undefined ? (
        <Skeleton className="h-7 w-full" />
      ) : groups.data.length === 0 ? (
        <p className="text-13 text-muted-foreground">
          There are no user groups yet. An Admin adds them on the Users page.
        </p>
      ) : (
        <Choices
          groups={groups.data}
          saved={saved.data}
          chosen={chosen ?? saved.data}
          onChoose={onChoose}
        />
      )}
      <p className="text-xs text-muted-foreground">
        Their members can explore it and ask agents about it. Dashboards that
        use it stay in Admins only folders.
      </p>
    </div>
  )
}

function Choices({
  groups,
  saved,
  chosen,
  onChoose,
}: {
  groups: readonly { id: string; name: string }[]
  saved: readonly string[]
  chosen: readonly string[]
  onChoose: (ids: string[] | undefined) => void
}) {
  return (
    <div className="flex max-h-56 flex-col overflow-y-auto">
      {groups.map((group) => (
        <label
          key={group.id}
          className="flex min-h-7 items-center gap-2 text-13 narrow:min-h-11"
        >
          <Checkbox
            checked={chosen.includes(group.id)}
            onCheckedChange={(on) => {
              const next = on
                ? [...chosen, group.id]
                : chosen.filter((id) => id !== group.id)
              onChoose(sameIds(next, saved) ? undefined : next)
            }}
          />
          <span className="min-w-0 truncate">{group.name}</span>
        </label>
      ))}
    </div>
  )
}
