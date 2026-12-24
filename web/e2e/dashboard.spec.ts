import { createDashboard, loadSpec, uniqueTitle } from "./api"
import { expectPanelsReady, openDashboard, panel } from "./dashboards"
import { expect, test } from "./fixtures"

test("a dashboard shows the shop's telemetry in every panel", async ({
  page,
  request,
}) => {
  const spec = { ...loadSpec("overview"), title: uniqueTitle("E2E overview") }
  const { id } = await createDashboard(request, spec)

  await openDashboard(page, id)
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(spec.title)
  await expectPanelsReady(page)
  await expect(
    panel(page, "Log rows by service").getByText("frontend", { exact: true })
  ).toBeVisible()
})
