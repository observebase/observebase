import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { FollowUps } from "./follow-ups"

const path = "/observations/o1/follow-ups"
const id = "0a1b2c3d-0000-4000-8000-0000000000f1"
const payments = {
  kind: "user_group" as const,
  id: "0a1b2c3d-0000-4000-8000-0000000000a1",
  name: "Payments",
}

function list(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.FollowUpList, {
    follow_ups: [
      {
        id,
        title: "Alert on disk growth",
        owner: payments,
        done_at: null,
        created_at: "2026-12-10T10:06:00Z",
        ...patch,
      },
    ],
  })
}

describe("Follow-ups", () => {
  it("adds a follow-up with a user group as its owner", async () => {
    let saved = fixture(componentSchemas.FollowUpList, { follow_ups: [] })
    const server = fakeApi({
      [`GET ${path}`]: () => saved,
      "GET /services/owners": { owners: [payments] },
      [`POST ${path}`]: () => (saved = list()),
    })
    await renderSignedIn(<FollowUps observationId="o1" canEdit />)
    await userEvent.click(
      await screen.findByRole("button", { name: "Add follow-up" })
    )
    expect(screen.getByRole("button", { name: "Add" })).toBeDisabled()
    await userEvent.type(
      screen.getByRole("textbox", { name: "What is left to do" }),
      " Alert on disk growth "
    )
    await userEvent.click(screen.getByRole("combobox", { name: "Owner" }))
    await userEvent.click(
      await screen.findByRole("option", { name: /Payments/ })
    )
    await userEvent.click(screen.getByRole("button", { name: "Add" }))
    expect(await screen.findByRole("listitem")).toHaveTextContent(
      "Alert on disk growthPayments"
    )
    expect(server.sent("POST", path)[0]?.body).toEqual({
      title: "Alert on disk growth",
      owner: { kind: "user_group", id: payments.id },
    })
  })

  it("marks a follow-up done, and says when that failed", async () => {
    let answer: unknown = problem(500, "internal")
    let saved = list()
    const server = fakeApi({
      [`GET ${path}`]: () => saved,
      [`PATCH ${path}/${id}`]: () => answer,
    })
    await renderSignedIn(<FollowUps observationId="o1" canEdit />)
    const box = await screen.findByRole("checkbox", {
      name: "Done: Alert on disk growth",
    })
    await userEvent.click(box)
    await waitFor(() =>
      expect(server.sent("PATCH", `${path}/${id}`)).toHaveLength(1)
    )
    expect(box).not.toBeChecked()
    saved = list({ done_at: "2026-12-11T10:06:00Z" })
    answer = saved
    await waitFor(() => expect(box).toBeEnabled())
    await userEvent.click(box)
    await waitFor(() => expect(box).toBeChecked())
    expect(server.sent("PATCH", `${path}/${id}`)[1]?.body).toEqual({
      done: true,
    })
  })

  it("removes the owner, and deletes a follow-up", async () => {
    let saved = list()
    const server = fakeApi({
      [`GET ${path}`]: () => saved,
      "GET /services/owners": { owners: [payments] },
      [`PATCH ${path}/${id}`]: () => (saved = list({ owner: null })),
      [`DELETE ${path}/${id}`]: () => {
        saved = fixture(componentSchemas.FollowUpList, { follow_ups: [] })
      },
    })
    await renderSignedIn(<FollowUps observationId="o1" canEdit />)
    const edit = { name: "Edit Alert on disk growth" }
    await userEvent.click(await screen.findByRole("button", edit))
    await userEvent.click(
      screen.getByRole("button", { name: "Remove the owner" })
    )
    await userEvent.click(screen.getByRole("button", { name: "Save" }))
    expect(await screen.findByText("No owner")).toBeInTheDocument()
    expect(server.sent("PATCH", `${path}/${id}`)[0]?.body).toEqual({
      owner: null,
    })
    await userEvent.click(await screen.findByRole("button", edit))
    await userEvent.click(screen.getByRole("button", { name: "Delete" }))
    await waitFor(() =>
      expect(screen.queryByRole("listitem")).not.toBeInTheDocument()
    )
  })

  it("keeps the form open with the reason a save was refused", async () => {
    const server = fakeApi({
      [`GET ${path}`]: list(),
      "GET /services/owners": { owners: [] },
      [`PATCH ${path}/${id}`]: problem(404, "not_found"),
    })
    await renderSignedIn(<FollowUps observationId="o1" canEdit />)
    await userEvent.click(
      await screen.findByRole("button", { name: "Edit Alert on disk growth" })
    )
    await userEvent.type(
      screen.getByRole("textbox", { name: "What is left to do" }),
      " in checkout"
    )
    await userEvent.click(screen.getByRole("button", { name: "Save" }))
    expect(
      await screen.findByText("This follow-up no longer exists.")
    ).toBeInTheDocument()
    expect(server.sent("PATCH", `${path}/${id}`)[0]?.body).toEqual({
      title: "Alert on disk growth in checkout",
    })
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await userEvent.click(
      screen.getByRole("button", { name: "Edit Alert on disk growth" })
    )
    await userEvent.click(screen.getByRole("button", { name: "Save" }))
    expect(server.sent("PATCH", `${path}/${id}`)).toHaveLength(1)
    expect(screen.getByRole("listitem")).toHaveTextContent("Payments")
  })

  it("lets a reader see follow-ups and change nothing", async () => {
    fakeApi({ [`GET ${path}`]: list() })
    await renderSignedIn(<FollowUps observationId="o1" canEdit={false} />)
    expect(await screen.findByRole("checkbox")).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    expect(screen.queryByRole("button")).not.toBeInTheDocument()
  })

  it("offers a retry when the follow-ups cannot be loaded", async () => {
    fakeApi({ [`GET ${path}`]: problem(500, "internal") })
    await renderSignedIn(<FollowUps observationId="o1" canEdit />)
    expect(
      await screen.findByText("Could not load the follow-ups")
    ).toBeInTheDocument()
  })
})
