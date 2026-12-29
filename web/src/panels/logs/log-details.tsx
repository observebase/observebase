import type { ReactNode } from "react"

import { BreakableName } from "@/components/breakable-name"
import { cn } from "@/lib/utils"

import type { FieldResolver } from "../field-config"
import { withUniqueKeys } from "../frames"
import { detailText, type LogDetail } from "./logs-model"

export function LogDetails({
  details,
  fields,
  zone,
  id,
  actions,
  layout = "panel",
}: {
  details: readonly LogDetail[]
  fields: FieldResolver
  zone: string | undefined
  id?: string
  actions?: ReactNode
  layout?: "panel" | "drawer"
}) {
  return (
    <>
      {actions ? (
        <div
          role="group"
          aria-label="Line actions"
          className="flex flex-wrap gap-2 px-2 pt-1.5"
        >
          {actions}
        </div>
      ) : null}
      <dl
        id={id}
        className={cn(
          "grid gap-x-3 gap-y-0.5",
          layout === "drawer"
            ? "grid-cols-[minmax(0,8rem)_minmax(0,1fr)] text-xs"
            : "grid-cols-[minmax(5rem,max-content)_minmax(0,1fr)] px-2 pt-0.5 pb-2"
        )}
      >
        {withUniqueKeys(details, (detail) => detail.name).map(
          ({ key, item: detail }) => (
            <div key={key} className="contents">
              <dt
                className={cn(
                  "text-muted-foreground",
                  layout === "drawer" && "font-mono [overflow-wrap:anywhere]"
                )}
              >
                <BreakableName name={detail.name} />
              </dt>
              <dd className="font-mono [overflow-wrap:anywhere] whitespace-pre-wrap">
                {detailText(fields, detail, zone)}
              </dd>
            </div>
          )
        )}
      </dl>
    </>
  )
}
