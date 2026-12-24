import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { zoneChoiceLabel, zoneChoices } from "@/lib/time"
import { cn } from "@/lib/utils"

import { useSetDashboardSearch } from "./search"
const levelWithButtonText = "[&_input]:pt-[3px] [&_input]:pb-[5px]"

const sizedLikeTheBox =
  "invisible col-start-1 row-start-1 h-0 overflow-hidden border-x pr-[calc(0.375rem+2rem+2px)] pl-2.5 text-13 whitespace-pre narrow:text-base"

type Props = { value: string; dashboardZone: string | undefined }

function useZoneChoice({ value, dashboardZone }: Props) {
  const setSearch = useSetDashboardSearch()
  const choices = zoneChoices()
  return {
    items: choices.includes(value) ? choices : [value, ...choices],
    label: zoneChoiceLabel(value),
    choose: (next: string) => {
      const own = dashboardZone ?? "browser"
      setSearch(
        (state) => ({ ...state, tz: next === own ? undefined : next }),
        { replace: true }
      )
    },
  }
}

export function ZonePicker(props: Props) {
  const { value } = props
  const { items, label, choose } = useZoneChoice(props)
  return (
    <div className="inline-grid">
      <span aria-hidden="true" className={sizedLikeTheBox}>
        {label}
      </span>
      <Combobox
        items={items}
        value={value}
        itemToStringLabel={zoneChoiceLabel}
        onValueChange={(next) => {
          if (next !== null) choose(next)
        }}
      >
        <ComboboxInput
          aria-label={`Time zone: ${label}`}
          title={`Time zone: ${label}`}
          placeholder="Search time zones"
          className={cn(
            "col-start-1 row-start-1 w-full contain-inline-size",
            levelWithButtonText
          )}
        />
        <ComboboxContent align="end" className="min-w-56">
          <ComboboxEmpty>No time zones found</ComboboxEmpty>
          <ComboboxList>
            {(zone: string) => (
              <ComboboxItem key={zone} value={zone}>
                {zoneChoiceLabel(zone)}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    </div>
  )
}
