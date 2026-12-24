import { render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ALL } from "@/dashboards/search"
import type { TextPanel } from "@/spec"
import { renderStatic } from "@/test/panel-render"

import { must } from "../must"
import { renderHtml } from "./html"
import { interpolateText } from "./interpolate"
import { isExternal, safeUrl } from "./safe-url"
import { hasMoreBelow } from "./scroll-hint"

const origin = "https://observebase.example"

function text(content: string, extra: Partial<TextPanel> = {}): TextPanel {
  return {
    id: "t1",
    type: "text",
    title: "Notes",
    gridPos: { x: 0, y: 0, w: 6, h: 4 },
    content,
    ...extra,
  }
}

function body(view: { container: HTMLElement }) {
  return must(view.container.querySelector<HTMLElement>("[data-text-panel]"))
}

function html(source: string) {
  return render(<div data-testid="html">{renderHtml(source)}</div>).getByTestId(
    "html"
  )
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe("text variables", () => {
  const vars = {
    env: ["prod", "a*b"],
    host: ["<b>x</b>"],
    any: [ALL],
    url: ["https://x.io", "me@x.io"],
  }

  it.each<[TextPanel["mode"] & string, string, string]>([
    [
      "markdown",
      "Env $env and ${host}",
      "Env prod, a\\*b and &lt;b&gt;x&lt;\\/b&gt;",
    ],
    ["markdown", "${url:raw}", "https\\:⁠\\/\\/x\\.io, me\\@⁠x\\.io"],
    ["html", "<p>${host}</p>", "<p>&lt;b&gt;x&lt;/b&gt;</p>"],
    ["code", "host=$host env=${env}", "host=<b>x</b> env=prod, a*b"],
    ["code", "$any and $missing", "All and $missing"],
  ])("escapes variables for %s mode", (mode, content, expected) => {
    expect(interpolateText(content, vars, mode)).toBe(expected)
  })

  it("does not treat inherited object keys as variables", () => {
    expect(interpolateText("$constructor", {}, "code")).toBe("$constructor")
  })
})

describe("safe urls", () => {
  it.each([
    ["https://x.io/a", "https://x.io/a"],
    ["http://x.io", "http://x.io"],
    ["mailto:ops@x.io", "mailto:ops@x.io"],
    ["/d/abc", "/d/abc"],
    ["javascript:alert(1)", ""],
    ["data:text/html,hi", ""],
    ["ftp://x.io", ""],
    ["http://[bad", ""],
  ])("keeps %s only for http(s), mailto and same-origin", (url, expected) => {
    expect(safeUrl(url, origin)).toBe(expected)
  })

  it.each([
    ["https://other.io", true],
    [`${origin}/d/x`, false],
    ["/d/x", false],
    ["mailto:a@b.c", false],
    ["http://[bad", true],
  ])("treats %s as external: %s", (url, external) => {
    expect(isExternal(url, origin)).toBe(external)
  })

  it.each([
    [{ scrollHeight: 500, clientHeight: 100, scrollTop: 0 }, true],
    [{ scrollHeight: 500, clientHeight: 100, scrollTop: 399 }, false],
  ])("says whether there is more below %o", (box, more) => {
    expect(hasMoreBelow(box)).toBe(more)
  })
})

describe("html sanitizing", () => {
  it("renders text with two unpaired low surrogates", () => {
    expect(html("<p>a\uDC00\uDC00b</p>").querySelector("p")).not.toBeNull()
  })

  it("removes scripts, styles, event handlers and unsafe urls", () => {
    const out = html(
      `<script>alert(1)</script><style>p{}</style><p onclick="x()">Hi</p>` +
        `<a href="javascript:alert(1)">bad</a><a href="mailto:ops@x.io">mail</a>` +
        `<iframe src="https://x.io"></iframe><input type="text" value="x">`
    )
    expect(out.innerHTML).not.toMatch(
      /script|style|onclick|iframe|javascript|<input/
    )
    expect(screen.getByText("Hi")).toBeInTheDocument()
    expect(screen.getByText("bad").closest("a")).toBeNull()
    expect(screen.getByRole("link", { name: "mail" })).toHaveAttribute(
      "href",
      "mailto:ops@x.io"
    )
  })

  it("keeps only safe inline styles", () => {
    const out = html(
      `<span style="color: red; background: url(x); position: fixed; display: grid">a</span>` +
        `<span style="display: contents; width: var(--x)">b</span>` +
        `<span style="margin-top: 2px; nonsense">c</span>`
    )
    const [a, b, c] = out.querySelectorAll("span")
    expect(a).toHaveAttribute("style", "color: red; display: grid;")
    expect(b).not.toHaveAttribute("style")
    expect(c).toHaveAttribute("style", "margin-top: 2px;")
  })

  it("keeps the extra formatting tags and table attributes", () => {
    const out = html(
      `<center><font color="red">f</font><u>u</u><mark>m</mark></center>` +
        `<table border="1"><caption>cap</caption><tr><td colspan="2" onclick="x">cell</td></tr></table>`
    )
    expect(out.querySelector("center font")).toHaveAttribute("color", "red")
    expect(out.querySelector("u")).toHaveTextContent("u")
    expect(screen.getByRole("table")).toHaveAttribute("border", "1")
    expect(screen.getByRole("cell", { name: "cell" })).toHaveAttribute(
      "colspan",
      "2"
    )
  })

  it("opens external links in a new tab and keeps internal ones in place", () => {
    html(
      `<a href="https://elsewhere.io">out</a><a href="/d/x">in</a><a>none</a>`
    )
    expect(screen.getByRole("link", { name: "out" })).toHaveAttribute(
      "target",
      "_blank"
    )
    expect(screen.getByRole("link", { name: "out" })).toHaveAttribute(
      "rel",
      "noopener noreferrer"
    )
    expect(screen.getByRole("link", { name: "in" })).not.toHaveAttribute(
      "target"
    )
    expect(screen.getByText("none").tagName).toBe("SPAN")
  })

  it("loads remote images through the asset route and drops unsafe ones", () => {
    const out = html(
      `<img src="https://cdn.io/a.png" alt="remote" width="20" height="50%">` +
        `<img src="/logo.png" alt="local" width="wide">` +
        `<img src="data:image/png;base64,AAAA" alt="inline">`
    )
    expect(screen.getByAltText("remote")).toHaveAttribute(
      "src",
      `/api/v1/assets/image?url=${encodeURIComponent("https://cdn.io/a.png")}`
    )
    expect(screen.getByAltText("remote")).toHaveStyle({
      width: "20px",
      height: "50%",
    })
    expect(screen.getByAltText("local")).toHaveAttribute("src", "/logo.png")
    expect(out).toHaveTextContent("inline")
    expect(screen.queryByAltText("inline")).toBeNull()
  })
})

describe("text panel", () => {
  it("renders markdown with tables, task lists and safe links", async () => {
    await renderStatic(
      text(
        "# Runbook\n\nSee [docs](https://docs.io) or [x](javascript:alert(1)).\n\n" +
          '| a | b |\n| - | - |\n| 1 | 2 |\n\n- [x] done\n\n<input type="text">\n\n' +
          "> quote\n\n```\ncode\n```\n\n![img](https://cdn.io/i.png)"
      )
    )
    expect(screen.getByRole("heading", { name: "Runbook" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "docs" })).toHaveAttribute(
      "target",
      "_blank"
    )
    expect(screen.getByText("x").closest("a")).toBeNull()
    expect(screen.getByRole("table")).toHaveTextContent("12")
    expect(screen.getByRole("checkbox")).toBeChecked()
    expect(screen.queryByRole("textbox")).toBeNull()
    expect(screen.getByAltText("img")).toBeInTheDocument()
  })

  it("renders html mode with variables escaped", async () => {
    const view = await renderStatic(
      text("<b>${who}</b><script>x</script>", { mode: "html" }),
      {
        vars: { who: ["<i>me</i>"] },
      }
    )
    expect(body(view.view)).toHaveAttribute("data-mode", "html")
    expect(view.view.container.querySelector("b")).toHaveTextContent(
      "<i>me</i>"
    )
    expect(view.view.container.querySelector("i, script")).toBeNull()
  })

  it.each([
    [false, ["line one", "line two"], []],
    [true, ["line one", "line two"], ["1", "2"]],
  ])(
    "renders code with line numbers %s",
    async (lineNumbers, lines, numbers) => {
      const view = await renderStatic(
        text("line one\nline two", {
          mode: "code",
          code: { language: "go", lineNumbers },
        })
      )
      const pre = must(view.view.container.querySelector("pre") ?? undefined)
      expect(pre).toHaveAttribute("data-language", "go")
      for (const line of lines) expect(pre).toHaveTextContent(line)
      const gutter = [...pre.querySelectorAll('[aria-hidden="true"]')].map(
        (cell) => cell.textContent
      )
      expect(gutter).toEqual(numbers)
    }
  )

  it("offers More when the text overflows and scrolls a page down", async () => {
    vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(900)
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(300)
    const scrollBy = vi.fn()
    HTMLElement.prototype.scrollBy = scrollBy
    const { user } = await renderStatic(text("long"))
    await user.click(await screen.findByRole("button", { name: "More" }))
    expect(scrollBy).toHaveBeenCalledWith({ top: 300, behavior: "smooth" })
  })
})
