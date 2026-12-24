import { createContext, useContext } from "react"
import { Tabs as TabsPrimitive } from "@base-ui/react/tabs"

import { cn } from "@/lib/utils"

import { segmentedItem, segmentedTrack } from "./segmented"

const withCount = "[&>[data-slot=count]]:ml-0"
const countOnTrack =
  "[&_[data-slot=count][data-tone=neutral]]:border-border [&_[data-slot=count][data-tone=neutral]]:bg-background"

const variants = {
  segmented: {
    list: segmentedTrack,
    tab: cn(segmentedItem, withCount, countOnTrack),
  },
  line: {
    list: "flex w-full items-end gap-[18px] border-b",
    tab: cn(
      withCount,
      "relative -mb-px inline-flex h-8.5 items-end justify-center gap-1.5 border-b-2 border-transparent px-0 pb-2 text-13 font-medium whitespace-nowrap text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-disabled:pointer-events-none data-disabled:opacity-50 data-active:border-foreground data-active:text-foreground"
    ),
  },
}

type Variant = keyof typeof variants

const VariantContext = createContext<Variant>("segmented")

function Tabs({ className, ...props }: TabsPrimitive.Root.Props) {
  return (
    <TabsPrimitive.Root
      className={cn("flex flex-col gap-2", className)}
      {...props}
    />
  )
}

function TabsList({
  className,
  variant = "segmented",
  ...props
}: TabsPrimitive.List.Props & { variant?: Variant }) {
  return (
    <VariantContext.Provider value={variant}>
      <TabsPrimitive.List
        className={cn(variants[variant].list, className)}
        {...props}
      />
    </VariantContext.Provider>
  )
}

function TabsTrigger({ className, ...props }: TabsPrimitive.Tab.Props) {
  const variant = useContext(VariantContext)
  return (
    <TabsPrimitive.Tab
      className={cn(variants[variant].tab, className)}
      {...props}
    />
  )
}

function TabsContent({ className, ...props }: TabsPrimitive.Panel.Props) {
  return (
    <TabsPrimitive.Panel
      className={cn("flex-1 text-sm outline-none", className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent }
