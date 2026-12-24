import { useState } from "react"
import { screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { SlashCommand } from "@/chat/slash-commands"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { PromptPicker } from "./prompt-picker"
import { usePromptPicker } from "./use-prompt-picker"

function prompt(id: string, name: string, body: string) {
  return fixture(componentSchemas.SavedPrompt, {
    id,
    name,
    body,
    owner: { id: editor.id, name: editor.name },
  })
}

function Box({
  enabled = true,
  commands = [],
  onCommand = () => undefined,
}: {
  enabled?: boolean
  commands?: SlashCommand[]
  onCommand?: (command: SlashCommand) => void
}) {
  const [value, setValue] = useState("")
  const picker = usePromptPicker({
    enabled,
    commands,
    value,
    onFill: setValue,
    onCommand,
  })
  return (
    <div>
      <textarea
        aria-label="Ask"
        value={value}
        {...picker.textareaAttributes}
        onChange={(event) => {
          setValue(event.target.value)
          picker.onValueChange(event.target.value)
        }}
        onKeyDown={(event) => {
          picker.handleKeyDown(event)
        }}
      />
      <output>{picker.announcement}</output>
      {picker.open ? (
        <PromptPicker picker={picker} principalId={editor.id} />
      ) : null}
    </div>
  )
}

const prompts = [
  prompt("p1", "Deploys", "recent deploys"),
  prompt("p2", "Errors", "error rate by route"),
  prompt("p3", "Slash", "/nested"),
]

describe("the saved prompt picker", () => {
  it("opens on a slash, filters as one types and fills the chosen body", async () => {
    fakeApi({ "GET /prompts": { prompts } })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })

    await user.type(box, "/")
    expect(await screen.findAllByRole("option")).toHaveLength(3)
    expect(screen.getByRole("status")).toHaveTextContent(
      "3 saved prompts. Up and down arrows to choose, Enter to fill."
    )
    expect(box).toHaveAttribute("aria-activedescendant")

    await user.type(box, "err")
    expect(screen.getAllByRole("option")).toHaveLength(1)
    expect(screen.getByRole("status")).toHaveTextContent("1 saved prompt.")
    await user.keyboard("{Enter}")

    expect(box).toHaveValue("error rate by route")
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument()
    expect(screen.getByRole("status")).toHaveTextContent(
      'Filled "Errors". Edit it or press Enter to send.'
    )
  })

  it("lists matching commands before the prompts and runs the chosen one", async () => {
    fakeApi({ "GET /prompts": { prompts } })
    const onCommand = vi.fn()
    const { user } = await renderSignedIn(
      <Box commands={["investigate", "import"]} onCommand={onCommand} />
    )
    const box = await screen.findByRole("textbox", { name: "Ask" })

    await user.type(box, "/")
    await waitFor(() => expect(screen.getAllByRole("option")).toHaveLength(5))
    expect(screen.getAllByRole("option")[0]).toHaveTextContent("/investigate")
    expect(screen.getByRole("status")).toHaveTextContent(
      "2 commands, 3 saved prompts."
    )
    await user.keyboard("{ArrowDown}{ArrowDown}{ArrowDown}{Enter}")
    expect(box).toHaveValue("error rate by route")

    await user.clear(box)
    await user.type(box, "/inv{Enter}")
    expect(onCommand).toHaveBeenCalledWith("investigate")
  })

  it("offers commands alone where saved prompts are off", async () => {
    const { sent } = fakeApi({})
    const onCommand = vi.fn()
    const { user } = await renderSignedIn(
      <Box enabled={false} commands={["investigate"]} onCommand={onCommand} />
    )
    const box = await screen.findByRole("textbox", { name: "Ask" })

    await user.type(box, "/inv")
    expect(screen.getAllByRole("option")).toHaveLength(1)
    expect(screen.queryByText("Saved prompts")).toBeNull()
    await user.type(box, "x")
    expect(screen.queryByRole("listbox")).toBeNull()
    expect(sent("GET", "/prompts")).toHaveLength(0)
  })

  describe("placement", () => {
    afterEach(() => {
      vi.restoreAllMocks()
    })

    function hostAt(top: number, bottom: number) {
      vi.spyOn(window, "innerHeight", "get").mockReturnValue(900)
      vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(
        300
      )
      vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(
        new DOMRect(0, top, 760, bottom - top)
      )
    }

    async function open() {
      fakeApi({ "GET /prompts": { prompts } })
      const { user } = await renderSignedIn(<Box />)
      await user.type(await screen.findByRole("textbox", { name: "Ask" }), "/")
      await screen.findAllByRole("option")
      return screen.getByRole("listbox").parentElement
    }

    it("opens above a composer docked at the bottom of the screen", async () => {
      hostAt(756, 846)
      expect(await open()).toHaveClass("bottom-[calc(100%+6px)]")
    })

    it("opens below a composer with room under it", async () => {
      hostAt(100, 190)
      expect(await open()).toHaveClass("top-[calc(100%+6px)]")
    })

    it("opens below when neither side fits and there is more room below", async () => {
      hostAt(300, 520)
      vi.spyOn(window, "innerHeight", "get").mockReturnValue(1000)
      vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(
        500
      )
      expect(await open()).toHaveClass("top-[calc(100%+6px)]")
    })
  })

  it("moves the active option with the arrows and wraps around", async () => {
    fakeApi({ "GET /prompts": { prompts } })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/")
    await screen.findAllByRole("option")

    const selected = () =>
      screen
        .getAllByRole("option")
        .findIndex((option) => option.getAttribute("aria-selected") === "true")
    expect(selected()).toBe(0)
    await user.keyboard("{ArrowUp}")
    expect(selected()).toBe(2)
    await user.keyboard("{ArrowDown}{ArrowDown}")
    expect(selected()).toBe(1)
  })

  it("closes on Escape and reopens on the down arrow", async () => {
    fakeApi({ "GET /prompts": { prompts } })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/de")
    await screen.findAllByRole("option")

    await user.keyboard("{Escape}")
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument()
    await user.keyboard("{ArrowDown}")
    expect(screen.getByRole("listbox")).toBeInTheDocument()
  })

  it("keeps the picker closed after filling a body that itself starts with a slash", async () => {
    fakeApi({ "GET /prompts": { prompts } })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/slash")
    await user.click(await screen.findByRole("option", { name: /Slash/ }))
    expect(box).toHaveValue("/nested")
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument()
  })

  it.each([
    [{ prompts: [] }, "No saved prompts yet."],
    [{ prompts }, "No saved prompts match."],
  ])("says when nothing matches %#", async (answer, text) => {
    fakeApi({ "GET /prompts": answer })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/zzz")
    expect(await screen.findByText(text, { selector: "p" })).toBeInTheDocument()
    expect(screen.getByRole("status")).toHaveTextContent(
      "No saved prompts match."
    )
  })

  it("says when the prompts cannot load", async () => {
    fakeApi({ "GET /prompts": problem(500, "internal") })
    const { user } = await renderSignedIn(<Box />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/")
    await waitFor(() =>
      expect(screen.getByRole("status")).toHaveTextContent(
        "Could not load saved prompts."
      )
    )
  })

  it("counts what it leaves out past fifty prompts", async () => {
    const many = Array.from({ length: 52 }, (_, index) =>
      prompt(`p${index}`, `Prompt ${index}`, `body ${index}`)
    )
    fakeApi({ "GET /prompts": { prompts: many } })
    const { user } = await renderSignedIn(<Box />)
    await user.type(await screen.findByRole("textbox", { name: "Ask" }), "/")
    expect(await screen.findByText(/Showing 50 of 52/)).toBeInTheDocument()
  })

  it("does nothing and loads nothing while disabled", async () => {
    const api = fakeApi({ "GET /prompts": { prompts } })
    const { user } = await renderSignedIn(<Box enabled={false} />)
    const box = await screen.findByRole("textbox", { name: "Ask" })
    await user.type(box, "/{ArrowDown}")
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument()
    expect(box).not.toHaveAttribute("aria-autocomplete")
    expect(api.requests).toHaveLength(0)
  })
})
