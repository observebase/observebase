import { useId, useState, type SubmitEvent } from "react"
import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { labelNamesQuery, labelValuesQuery } from "@/panel-editor/queries"
import type { AdhocVariable } from "@/spec"

import {
  keyHint,
  listedFilterProblem,
  listedProblemHint,
  maxAdhocFilters,
  opsFor,
  validFilter,
  validKey,
  type AdhocFilter,
  type AdhocOp,
} from "./adhoc"
import { SuggestInput } from "./suggest-input"

type FieldProps = {
  id: string
  value: string
  suggestions: string[] | undefined
  onChange: (value: string) => void
}

function NameField({ id, value, suggestions, onChange }: FieldProps) {
  if (suggestions === undefined) {
    return (
      <Input
        id={id}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    )
  }
  return (
    <SuggestInput
      id={id}
      value={value}
      suggestions={suggestions}
      onChange={onChange}
    />
  )
}

type Props = {
  variable: AdhocVariable
  datasource: string
  datasourceType: string | undefined
  count: number
  onAdd: (filter: AdhocFilter) => void
}

function useListedLabels(
  variable: AdhocVariable,
  datasource: string,
  suggests: boolean,
  key: string
) {
  const names = useQuery({
    ...labelNamesQuery(datasource, {}),
    enabled: suggests && variable.keys === undefined,
  })
  const keyList = variable.keys ?? (suggests ? names.data?.labels : undefined)
  const keyKnown = suggests && (keyList?.includes(key) ?? false)
  const values = useQuery({
    ...labelValuesQuery(datasource, key, {}),
    enabled: keyKnown,
  })
  const loadedValues = values.data?.values
  return {
    keyList,
    valueList: keyKnown ? loadedValues : undefined,
    loadedValues,
  }
}

function keyProblem(
  { key, value }: AdhocFilter,
  datasourceType: string | undefined,
  listedHint: string | null
): string | null {
  if (key !== "" && !validKey(key, datasourceType)) {
    return keyHint(datasourceType)
  }
  return key === "" && value === "" ? null : listedHint
}

function Hint({ text }: { text: string | null }) {
  return text === null ? null : (
    <p className="text-xs text-destructive">{text}</p>
  )
}

export function AdhocFilterForm({
  variable,
  datasource,
  datasourceType,
  count,
  onAdd,
}: Props) {
  const keyId = useId()
  const opId = useId()
  const valueId = useId()
  const [key, setKey] = useState("")
  const [op, setOp] = useState<AdhocOp>("=")
  const [value, setValue] = useState("")

  const suggests = datasourceType === "prometheus"
  const { keyList, valueList, loadedValues } = useListedLabels(
    variable,
    datasource,
    suggests,
    key
  )

  const ops = opsFor(datasourceType)
  const full = count >= maxAdhocFilters
  const filter: AdhocFilter = { key, op, value }
  const listedProblem = variable.listedValuesOnly
    ? listedFilterProblem(filter, keyList, valueList)
    : null
  const canAdd =
    !full &&
    value !== "" &&
    validFilter(filter, datasourceType) &&
    listedProblem === null

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (canAdd) onAdd(filter)
  }

  return (
    <form className="flex flex-col gap-2.5" onSubmit={submit}>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={keyId}>Key</Label>
        <NameField
          id={keyId}
          value={key}
          suggestions={keyList ?? (suggests ? [] : undefined)}
          onChange={setKey}
        />
        <Hint
          text={keyProblem(
            filter,
            datasourceType,
            listedProblem === "key" ? listedProblemHint.key : null
          )}
        />
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={opId}>Operator</Label>
        <Select
          items={ops.map((item) => ({ value: item, label: item }))}
          value={op}
          onValueChange={(next) => {
            if (next !== null) setOp(next)
          }}
        >
          <SelectTrigger id={opId} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {ops.map((item) => (
              <SelectItem key={item} value={item}>
                {item}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={valueId}>Value</Label>
        <NameField
          id={valueId}
          value={value}
          suggestions={suggests ? (loadedValues ?? []) : undefined}
          onChange={setValue}
        />
        <Hint
          text={
            listedProblem === "value" && value !== ""
              ? listedProblemHint.value
              : null
          }
        />
      </div>
      <Hint text={full ? "At most 20 filters." : null} />
      <div className="flex justify-end">
        <Button type="submit" size="sm" disabled={!canAdd}>
          Add
        </Button>
      </div>
    </form>
  )
}
