import real from "./real-samples.json"

export type Sample = { name: string; markdown: string }

const uuid = "7f0c1d2e-5a4b-4c3d-8e9f-0a1b2c3d4e5f"

const written: Sample[] = [
  {
    name: "postmortem summary",
    markdown:
      "## Incident summary\n\n- Resolved with: ~~~ rolled back\n- First alert: 2026-12-01 10:00 UTC\n- Last alert resolved: 2026-12-01 10:42 UTC\n- From the first alert to the last one resolved: 42m",
  },
  {
    name: "postmortem timeline",
    markdown:
      "## Timeline\n\n- 2026-12-01 09:55 UTC Deploy: \\# checkout \\[v2\\](https://evil.test)\n- 2026-12-01 10:00 UTC Alert fired: HighErrorRate",
  },
  {
    name: "postmortem follow-ups",
    markdown:
      "## Follow-ups\n\n- Roll back \\*v2\\*. Owner: ed. Done: 2026-12-01 11:00 UTC\n- Write a runbook",
  },
  {
    name: "postmortem prompt",
    markdown: "## Impact\n\n_Say who was affected, how, and for how long._",
  },
  {
    name: "postmortem left out",
    markdown:
      "## Root cause\n\n- Latest finding: A bad deploy\n\n_Left out for length: 30 of 50 lines._",
  },
  {
    name: "escaped metric name",
    markdown:
      "## Impact\n\n- From the latest finding: http\\_requests\\_total rose \\<5% \\| \\`checkout\\` a\\\\b",
  },
  {
    name: "causes section",
    markdown:
      "The pool is full.\n\n### Causes\n\n1. **checkout\\_db** · resource · high confidence (0.82): The pool is exhausted. Trigger: config change POOL\\_SIZE.\n2. **cache** · knock-on of checkout\\_db: Evictions.\n\n### Unconfirmed causes\n\n- **flag** · estimated low, not scored: The flag may match.",
  },
  {
    name: "observation link",
    markdown: `See [Checkout slowed down](/o/${uuid}) and [the panel](/d/${uuid}?panel=p1&from=1&to=2).`,
  },
]

const constructs: Sample[] = [
  {
    name: "table",
    markdown:
      "| Route | p99 |\n|---|---|\n| /cart | 523 ms |\n| /pay | 81 ms |",
  },
  {
    name: "table padded and aligned",
    markdown: "| Route | p99 |\n| :---- | ---: |\n| `/cart` | **523 ms** |",
  },
  {
    name: "table escaped pipe",
    markdown: "| Query | n |\n| --- | --- |\n| `a \\| b` | 1 |",
  },
  {
    name: "code fence",
    markdown:
      '```promql\nsum(rate(http_requests_total{job="a"}[5m])) by (route)\n```',
  },
  { name: "code fence with meta", markdown: "```sql title=x\nSELECT 1\n```" },
  { name: "tilde fence", markdown: "~~~\na\n~~~" },
  { name: "indented code", markdown: "Text\n\n    up == 0\n\nMore" },
  { name: "code holding a fence", markdown: "````\n```\nx\n```\n````" },
  { name: "inline code", markdown: "Use `rate(x[5m])` and ``a`b``." },
  {
    name: "emphasis stars",
    markdown: "A **bold** and *slanted* and ***both*** word.",
  },
  { name: "emphasis underscores", markdown: "A __bold__ and _slanted_ word." },
  { name: "strikethrough", markdown: "Not ~~this~~ that." },
  { name: "nested bullets", markdown: "- one\n  - two\n    - three\n- four" },
  { name: "nested mixed list", markdown: "1. one\n   - a\n   - b\n2. two" },
  { name: "star bullets", markdown: "* one\n* two" },
  { name: "plus bullets", markdown: "+ one\n+ two" },
  { name: "loose list", markdown: "- one\n\n- two" },
  { name: "list with paragraphs", markdown: "- one\n\n  more\n- two" },
  { name: "ordered from three", markdown: "3. three\n4. four" },
  { name: "ordered all ones", markdown: "1. one\n1. two" },
  { name: "ordered with bracket", markdown: "1) one\n2) two" },
  { name: "task list", markdown: "- [ ] open\n- [x] done" },
  { name: "nested task list", markdown: "- [ ] open\n  - [x] done" },
  { name: "mixed task list", markdown: "- [ ] open\n- plain" },
  { name: "quote", markdown: "> one\n> two\n>\n> three" },
  { name: "quote with list", markdown: "> - a\n> - b" },
  { name: "alert quote", markdown: "> [!NOTE]\n> Read this." },
  { name: "headings", markdown: "# One\n\n## Two\n\n###### Six" },
  { name: "closed heading", markdown: "## Two ##" },
  { name: "underlined heading", markdown: "Title\n=====\n\nText" },
  { name: "heading next to text", markdown: "## Two\nText right after" },
  { name: "text next to list", markdown: "Causes:\n- one\n- two" },
  { name: "rule", markdown: "a\n\n---\n\nb" },
  { name: "star rule", markdown: "a\n\n***\n\nb" },
  { name: "soft break", markdown: "one\ntwo" },
  { name: "hard break spaces", markdown: "one  \ntwo" },
  { name: "hard break backslash", markdown: "one\\\ntwo" },
  { name: "autolink", markdown: "Go to https://example.com/a_b now." },
  { name: "angle link", markdown: "Go to <https://example.com>." },
  {
    name: "link with title",
    markdown: 'A [link](https://example.com "Title").',
  },
  { name: "code in link", markdown: "A [`code`](https://example.com) here." },
  {
    name: "reference link",
    markdown: "A [link][1].\n\n[1]: https://example.com",
  },
  { name: "footnote", markdown: "Fact.[^1]\n\n[^1]: Source." },
  { name: "image", markdown: "![alt](https://example.com/a.png)" },
  {
    name: "image in text",
    markdown: "See ![alt](https://example.com/a.png) here.",
  },
  { name: "user mention", markdown: `Ask @[Ed Lee](user:${uuid}) today.` },
  { name: "observer mention", markdown: "Ask @observer today." },
  {
    name: "escaped characters",
    markdown: "a \\* b \\_c\\_ \\[x\\] \\# 1\\. \\<b\\> \\| \\`q\\`",
  },
  {
    name: "bare special characters",
    markdown: "5 * 3 < 20 & a_b_c [x] #1 ~5 | 2 > 1",
  },
  { name: "entities", markdown: "a &amp; b &lt;c&gt; &nbsp;d &copy;" },
  {
    name: "label selector",
    markdown: 'http_requests_total{job="api",code=~"5.."} rose',
  },
  { name: "inline html", markdown: "Press <kbd>K</kbd> or <mark>this</mark>." },
  { name: "html line break", markdown: "a<br>b" },
  {
    name: "html block",
    markdown: '<div style="color:red">\n\n**hot**\n\n</div>',
  },
  {
    name: "details block",
    markdown: "<details><summary>More</summary>\n\nText\n\n</details>",
  },
  { name: "html comment", markdown: "a\n\n<!-- hidden -->\n\nb" },
  { name: "three blank lines", markdown: "a\n\n\n\nb" },
  { name: "trailing newline", markdown: "a\n" },
  { name: "windows line ends", markdown: "a\r\n\r\nb" },
  { name: "leading blank line", markdown: "\n\na" },
  { name: "emoji and accents", markdown: "Café 🚀 naïve" },
  { name: "fact placeholder", markdown: "p99 is {{f1}} now." },
]

export const realSamples: Sample[] = [
  ...real.map(({ from, markdown }, index) => ({
    name: `${from} ${index}`,
    markdown,
  })),
  ...written,
]

export const constructSamples = constructs
