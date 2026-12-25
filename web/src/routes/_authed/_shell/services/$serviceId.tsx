import { createFileRoute } from "@tanstack/react-router"

import { ServicePage } from "@/services/service-page"

export const Route = createFileRoute("/_authed/_shell/services/$serviceId")({
  staticData: {
    crumbs: [{ label: "Services", to: "/services" }],
    pageTitle: true,
  },
  component: ServiceRoute,
})

function ServiceRoute() {
  const { serviceId } = Route.useParams()
  return <ServicePage key={serviceId} serviceId={serviceId} />
}
