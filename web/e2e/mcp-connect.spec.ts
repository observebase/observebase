import { createHash, randomBytes } from "node:crypto"

import { expect, test } from "./fixtures"
import { mcpTool } from "./mcp"

const redirectUri = "http://127.0.0.1:47613/callback"

function base64url(bytes: Buffer): string {
  return bytes.toString("base64url")
}

test("a user approves an MCP client, which then calls tools as them", async ({
  page,
  request,
  baseURL,
}) => {
  const registered = await request.post("/oauth/register", {
    data: {
      client_name: "e2e-connect",
      redirect_uris: [redirectUri],
      grant_types: ["authorization_code", "refresh_token"],
      response_types: ["code"],
      token_endpoint_auth_method: "none",
    },
  })
  expect(registered.status()).toBe(201)
  const { client_id: clientId } = (await registered.json()) as {
    client_id: string
  }

  const verifier = base64url(randomBytes(32))
  const challenge = base64url(createHash("sha256").update(verifier).digest())
  const state = base64url(randomBytes(16))
  const resource = `${baseURL ?? ""}/mcp`

  let callback: URL | undefined
  await page.route(`${redirectUri}**`, async (route) => {
    callback = new URL(route.request().url())
    await route.fulfill({ contentType: "text/plain", body: "connected" })
  })

  const authorize = new URLSearchParams({
    response_type: "code",
    client_id: clientId,
    redirect_uri: redirectUri,
    state,
    code_challenge: challenge,
    code_challenge_method: "S256",
    resource,
  })
  await page.goto(`/oauth/authorize?${authorize.toString()}`)
  await expect(page).toHaveURL(/\/connect\/[0-9a-f-]{36}$/)
  await expect(
    page.getByRole("heading", {
      name: /^Connect .*e2e-connect.* to Observebase$/,
    })
  ).toBeVisible()
  await page.getByRole("button", { name: "Approve" }).click()
  await expect(page).toHaveURL(new RegExp(`^${redirectUri}\\?`))

  expect(callback?.searchParams.get("state")).toBe(state)
  const code = callback?.searchParams.get("code") ?? ""
  expect(code).not.toBe("")

  const exchanged = await request.post("/oauth/token", {
    form: {
      grant_type: "authorization_code",
      code,
      client_id: clientId,
      redirect_uri: redirectUri,
      code_verifier: verifier,
      resource,
    },
  })
  expect(exchanged.status()).toBe(200)
  const { access_token: accessToken } = (await exchanged.json()) as {
    access_token: string
  }

  const datasources = (await mcpTool(
    request,
    accessToken,
    "list_datasources",
    {}
  )) as { datasources: Array<{ uid: string }> }
  expect(datasources.datasources.map((source) => source.uid)).toContain("prom")
})
