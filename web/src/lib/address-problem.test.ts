import { describe, expect, it } from "vitest"

import { addressProblem, type AddressRules } from "./address-problem"

const example = "https://hooks.example.com/a"

describe("addressProblem", () => {
  it.each<[string, Partial<AddressRules>, string | undefined]>([
    ["", { empty: "Enter an address." }, "Enter an address."],
    ["nope", {}, `Enter a full http or https URL, such as ${example}.`],
    [
      "nope",
      { https: true },
      `Enter a full https address, such as ${example}.`,
    ],
    [
      "ftp://a.example.com",
      {},
      "The address must start with http:// or https://.",
    ],
    [
      "http://a.example.com",
      { https: true, noun: "URL" },
      "The URL must start with https://.",
    ],
    [
      "https://a.example.com/x",
      { maxBytes: 10 },
      "The address can be at most 10 characters.",
    ],
    ["http://localhost:9090", {}, undefined],
    [
      "https://localhost",
      { publicHost: "hooks.example.com" },
      "The address must use a public domain name, like hooks.example.com. localhost and IP addresses are refused.",
    ],
    [
      "https://10.0.0.1",
      { publicHost: "x.com" },
      expect.stringMatching(/^The address must use a public/) as string,
    ],
    [
      "https://[::1]",
      { publicHost: "x.com" },
      expect.stringMatching(/^The address must use a public/) as string,
    ],
    ["https://hooks.example.com", { publicHost: "x.com" }, undefined],
    [
      "https://a.example.com",
      { check: (url) => (url.pathname === "/" ? "Add a path." : undefined) },
      "Add a path.",
    ],
  ])("checks %j with %j", (url, rules, problem) => {
    expect(addressProblem(url, { example, ...rules })).toEqual(problem)
  })
})
