import { useRef, useState } from "react"
import { useNavigate, useRouteContext } from "@tanstack/react-router"
import { PlusIcon } from "lucide-react"

import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { roleAtLeast } from "@/lib/roles"

import type { ServicesSearch } from "./search"
import { ServiceDialog } from "./service-dialog"
import { ServiceList } from "./service-list"
import { ServiceMap } from "./service-map"

type Props = {
  search: ServicesSearch
  onSearch: (next: ServicesSearch) => void
}

export function ServicesPage({ search, onSearch }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const navigate = useNavigate()
  const addButton = useRef<HTMLButtonElement>(null)
  const [adding, setAdding] = useState(false)
  return (
    <>
      <PageHeader
        title="Services"
        actions={
          roleAtLeast(principal.role, "editor") ? (
            <Button ref={addButton} onClick={() => setAdding(true)}>
              <PlusIcon aria-hidden="true" />
              Add service
            </Button>
          ) : null
        }
      />
      <Tabs
        value={search.view ?? "list"}
        onValueChange={(next) =>
          onSearch({ ...search, view: next === "map" ? "map" : undefined })
        }
        className="pb-3"
      >
        <TabsList aria-label="View">
          <TabsTrigger value="list">List</TabsTrigger>
          <TabsTrigger value="map">Map</TabsTrigger>
        </TabsList>
      </Tabs>
      {search.view === "map" ? (
        <ServiceMap />
      ) : (
        <ServiceList search={search} onSearch={onSearch} />
      )}
      {adding ? (
        <ServiceDialog
          onClose={() => setAdding(false)}
          onSaved={(service) =>
            void navigate({
              to: "/services/$serviceId",
              params: { serviceId: service.id },
            })
          }
          finalFocus={addButton}
        />
      ) : null}
    </>
  )
}
