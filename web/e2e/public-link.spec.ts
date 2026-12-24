import { request as apiRequest } from "@playwright/test"

import { loadSpec, mutationHeaders, uniqueTitle } from "./api"
import { authFile } from "./auth-file"
import { expectPanelsReady } from "./dashboards"
import { expect, test } from "./fixtures"

test.use({ storageState: { cookies: [], origins: [] } })

async function publicLinkAddress(baseURL: string, title: string) {
  const api = await apiRequest.newContext({ baseURL, storageState: authFile })
  try {
    const folders = await api.get("/api/v1/folders")
    expect(folders.status()).toBe(200)
    const { folders: list } = (await folders.json()) as {
      folders: Array<{ id: string; general: boolean }>
    }
    const general = list.find((folder) => folder.general)
    if (general === undefined) throw new Error("no General folder")
    const created = await api.post("/api/v1/dashboards", {
      headers: mutationHeaders,
      data: {
        spec: { ...loadSpec("overview"), title },
        folder_id: general.id,
      },
    })
    expect(created.status()).toBe(201)
    const { dashboard } = (await created.json()) as {
      dashboard: { id: string }
    }
    const link = await api.post(
      `/api/v1/dashboards/${dashboard.id}/public-links`,
      { headers: mutationHeaders, data: { variables: "free", label: "e2e" } }
    )
    expect(link.status()).toBe(201)
    return ((await link.json()) as { url: string }).url
  } finally {
    await api.dispose()
  }
}

test("a public link shows the dashboard and its data to someone signed out", async ({
  page,
  baseURL,
}) => {
  const title = uniqueTitle("E2E public")
  const address = await publicLinkAddress(baseURL ?? "", title)

  await page.goto(address)
  await expect(page).toHaveURL(/\/p\/[\w-]+$/)
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(title)
  await expectPanelsReady(page)
  await expect(page.getByText("admin@example.com")).toHaveCount(0)
})
