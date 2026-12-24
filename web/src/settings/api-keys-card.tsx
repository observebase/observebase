import { Link } from "@tanstack/react-router"
import { ArrowRightIcon } from "lucide-react"

import { buttonVariants } from "@/components/ui/button"
import { cn } from "@/lib/utils"

import { SettingsCard } from "./settings-card"

export function ApiKeysCard() {
  return (
    <SettingsCard
      title="API keys"
      action={
        <Link
          to="/keys"
          className={cn(
            buttonVariants({ variant: "outline", size: "sm" }),
            "narrow:h-11"
          )}
        >
          Open API keys
          <ArrowRightIcon aria-hidden="true" />
        </Link>
      }
    />
  )
}
