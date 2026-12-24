import { CalendarIcon, GaugeIcon, ZapIcon, type LucideIcon } from "lucide-react"

type Starter = { icon: LucideIcon; text: string }

const starters: readonly Starter[] = [
  {
    icon: GaugeIcon,
    text: "Watch checkout errors and find what they follow",
  },
  { icon: CalendarIcon, text: "Check cart health every night at 02:00" },
  {
    icon: ZapIcon,
    text: "Look at every deploy to payment and tell me if it broke something",
  },
]

export function DescribeStarters({
  onPick,
}: {
  onPick: (text: string) => void
}) {
  return (
    <section aria-labelledby="describe-starters" className="flex flex-col">
      <h3 id="describe-starters" className="pb-0.5 text-13 font-medium">
        Try one
      </h3>
      <ul className="flex flex-col">
        {starters.map((starter) => (
          <li key={starter.text}>
            <button
              type="button"
              className="-mx-2.5 flex min-h-11 w-[calc(100%+20px)] items-center gap-2.5 rounded-card px-2.5 py-1.5 text-left text-sm hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
              onClick={() => onPick(starter.text)}
            >
              <span className="grid size-5 flex-none place-items-center text-muted-foreground">
                <starter.icon aria-hidden="true" className="size-3.5" />
              </span>
              {starter.text}
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
