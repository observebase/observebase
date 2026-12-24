import { Button as ButtonPrimitive } from "@base-ui/react/button"
import { cn } from "@/lib/utils"

const base =
  "inline-flex shrink-0 items-center justify-center rounded-control border border-transparent text-13 font-medium whitespace-nowrap outline-none select-none focus-visible:ring-2 focus-visible:ring-ring disabled:pointer-events-none disabled:opacity-50 aria-disabled:pointer-events-none aria-disabled:opacity-50 motion-safe:transition-transform motion-safe:duration-100 motion-safe:ease-out [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4"

const labelledPress = "motion-safe:active:not-aria-[haspopup]:translate-y-px"
const iconPress = "motion-safe:active:scale-96"

const variantClasses = {
  default:
    "bg-primary text-primary-foreground hover:bg-primary-hover focus-visible:ring-offset-2 focus-visible:ring-offset-background active:bg-primary-hover",
  outline:
    "border-border bg-background hover:bg-muted hover:text-foreground aria-expanded:bg-muted aria-expanded:text-foreground",
  secondary:
    "bg-secondary text-secondary-foreground hover:bg-[color-mix(in_oklch,var(--secondary),var(--foreground)_5%)] aria-expanded:bg-secondary aria-expanded:text-secondary-foreground",
  ghost:
    "hover:bg-muted hover:text-foreground focus-visible:bg-muted aria-expanded:bg-muted aria-expanded:text-foreground aria-pressed:bg-muted aria-pressed:text-foreground",
  destructive:
    "bg-destructive/10 text-destructive hover:bg-destructive/20 dark:bg-destructive/20 dark:hover:bg-destructive/30",
  link: "text-primary underline-offset-4 hover:underline",
} as const

const sizeClasses = {
  default: `h-8 gap-1.5 px-3 has-data-[icon=inline-end]:pr-2 has-data-[icon=inline-start]:pl-2 ${labelledPress}`,
  sm: `h-7 gap-1 px-2.5 has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5 [&_svg:not([class*='size-'])]:size-3.5 ${labelledPress}`,
  xs: `h-6 gap-1 px-2 text-xs has-data-[icon=inline-end]:pr-1.5 has-data-[icon=inline-start]:pl-1.5 [&_svg:not([class*='size-'])]:size-3 ${labelledPress}`,
  icon: `size-8 ${iconPress}`,
  "icon-touch": `size-11 ${iconPress}`,
  "icon-sm": `size-7 ${iconPress}`,
  "icon-xs": `size-6 [&_svg:not([class*='size-'])]:size-3 ${iconPress}`,
} as const

type ButtonVariant = keyof typeof variantClasses
type ButtonSize = keyof typeof sizeClasses

const iconSizes: readonly ButtonSize[] = [
  "icon",
  "icon-touch",
  "icon-sm",
  "icon-xs",
]

function buttonVariants({
  variant,
  size = "default",
  className,
}: {
  variant?: ButtonVariant | undefined
  size?: ButtonSize | undefined
  className?: string | undefined
} = {}) {
  const resolved = variant ?? (iconSizes.includes(size) ? "ghost" : "default")
  return cn(base, variantClasses[resolved], sizeClasses[size], className)
}

function Button({
  className,
  variant,
  size,
  ...props
}: Omit<ButtonPrimitive.Props, "className"> & {
  className?: string | undefined
  variant?: ButtonVariant | undefined
  size?: ButtonSize | undefined
}) {
  return (
    <ButtonPrimitive
      className={buttonVariants({ variant, size, className })}
      {...props}
    />
  )
}

export { Button, buttonVariants }
