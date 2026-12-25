import { PageHeader } from "@/components/page-header"

import type { ServicesSearch } from "./search"
import { ServiceList } from "./service-list"

type Props = {
  search: ServicesSearch
  onSearch: (next: ServicesSearch) => void
}

export function ServicesPage({ search, onSearch }: Props) {
  return (
    <>
      <PageHeader title="Services" />
      <ServiceList search={search} onSearch={onSearch} />
    </>
  )
}
