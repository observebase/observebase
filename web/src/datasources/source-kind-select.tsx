import type { RefObject } from "react"

import { useServerOffers } from "@/api/me"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectSeparator,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import { datasourceTypes, isDatasourceType, type DatasourceType } from "./draft"
import { intoElementRef } from "./element-ref"

export type SourceKind = DatasourceType | "mcp"

const mcpKind = { value: "mcp", label: "MCP server" } as const

const kinds: { value: SourceKind; label: string }[] = [
  ...datasourceTypes,
  mcpKind,
]

function isSourceKind(value: string): value is SourceKind {
  return value === mcpKind.value || isDatasourceType(value)
}

type Props = {
  id: string
  value: SourceKind | ""
  onChange: (kind: SourceKind) => void
  triggerRef?: RefObject<HTMLElement | null>
  types?: readonly DatasourceType[]
  invalid?: boolean
  describedBy?: string | undefined
}

export function SourceKindSelect({
  id,
  value,
  onChange,
  triggerRef,
  types,
  invalid,
  describedBy,
}: Props) {
  const offersMcp = useServerOffers().mcp_sources && types === undefined
  const limitedTo = types === undefined ? null : new Set(types)
  const offered =
    limitedTo === null
      ? datasourceTypes
      : datasourceTypes.filter((type) => limitedTo.has(type.value))
  return (
    <Select
      items={kinds}
      value={value === "" ? null : value}
      onValueChange={(pick) => {
        if (pick !== null && isSourceKind(pick)) onChange(pick)
      }}
    >
      <SelectTrigger
        id={id}
        ref={intoElementRef(triggerRef)}
        className="w-full narrow:h-11"
        aria-invalid={invalid}
        aria-describedby={describedBy}
      >
        <SelectValue placeholder="Choose a type" />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {offered.map((type) => (
          <SelectItem key={type.value} value={type.value}>
            {type.label}
          </SelectItem>
        ))}
        {offersMcp ? (
          <>
            <SelectSeparator />
            <SelectItem value={mcpKind.value}>{mcpKind.label}</SelectItem>
          </>
        ) : null}
      </SelectContent>
    </Select>
  )
}
