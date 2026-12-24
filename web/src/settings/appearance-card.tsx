import { savePreferences } from "@/api/preferences"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { storedZone, useTimeZone } from "@/lib/preferences"
import { isThemePreference, themeChoices, useTheme } from "@/lib/theme"
import { zoneChoiceLabel, zoneChoices } from "@/lib/time"

import { SettingsCard } from "./settings-card"
import { SettingsSection } from "./settings-section"

const radioRowClass =
  "flex min-h-9 cursor-pointer items-center gap-2.5 px-4 text-13 hover:bg-canvas narrow:min-h-11"

export function AppearanceSection() {
  const { preference, setPreference } = useTheme()
  const timeZone = useTimeZone()
  const zones = zoneChoices()
  return (
    <SettingsSection title="Appearance">
      <SettingsCard title="Theme">
        <RadioGroup
          aria-label="Theme"
          className="gap-0 divide-y"
          value={preference}
          onValueChange={(value) => {
            if (isThemePreference(value)) setPreference(value)
          }}
        >
          {themeChoices.map((choice) => (
            <label key={choice.value} className={radioRowClass}>
              <RadioGroupItem value={choice.value} />
              {choice.label}
            </label>
          ))}
        </RadioGroup>
      </SettingsCard>
      <SettingsCard title="Time zone">
        <div className="px-4 py-3">
          <Combobox
            items={zones}
            value={timeZone}
            itemToStringLabel={zoneChoiceLabel}
            onValueChange={(next) => {
              if (next === null) return
              void savePreferences({ time_zone: storedZone(next) })
            }}
          >
            <ComboboxInput
              aria-label="Time zone"
              placeholder="Search time zones"
              className="w-72 max-w-full"
            />
            <ComboboxContent align="start" className="min-w-56">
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
      </SettingsCard>
    </SettingsSection>
  )
}
