import { lazy, Suspense, type ComponentProps } from "react"

import { guardLoad } from "@/panels/renderer-load"

const ThreadList = lazy(guardLoad(() => import("./thread-list")))

export function OpenThreadList(props: ComponentProps<typeof ThreadList>) {
  return (
    <Suspense>
      <ThreadList {...props} />
    </Suspense>
  )
}
