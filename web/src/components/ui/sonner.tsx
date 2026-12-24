import { liveToastDuration, liveToasterId } from "@/inbox/live-toasts"
import { useTheme } from "@/lib/theme"
import { Toaster as Sonner, type ToasterProps } from "sonner"
import {
  CircleCheckIcon,
  InfoIcon,
  TriangleAlertIcon,
  OctagonXIcon,
} from "lucide-react"

const Toaster = ({ ...props }: ToasterProps) => {
  const { resolved } = useTheme()

  return (
    <Sonner
      theme={resolved}
      icons={{
        success: <CircleCheckIcon className="size-4" />,
        info: <InfoIcon className="size-4" />,
        warning: <TriangleAlertIcon className="size-4" />,
        error: <OctagonXIcon className="size-4" />,
      }}
      style={{
        "--normal-bg": "var(--popover)",
        "--normal-text": "var(--popover-foreground)",
        "--normal-border": "var(--border)",
        "--border-radius": "var(--radius-card)",
      }}
      {...props}
    />
  )
}

const LiveToaster = () => (
  <Toaster
    id={liveToasterId}
    position="top-right"
    offset={{ top: 52, right: 16 }}
    mobileOffset={{ top: 60, right: 16 }}
    duration={liveToastDuration}
    closeButton
  />
)

export { Toaster, LiveToaster }
