package surface

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const surfacesPath = "../../reference/surfaces.md"

func TestSurfacesReferenceIsCurrent(t *testing.T) {
	want := renderSurfaces(operations(t))
	if *update {
		if err := os.WriteFile(surfacesPath, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(surfacesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("reference/surfaces.md is out of date; run make generate")
	}
}

func renderSurfaces(ops []operation) string {
	var b strings.Builder
	b.WriteString(`---
title: Operations, tools and commands
description: Every API operation with the MCP tools and the CLI commands that reach it, and where agents and the CLI stop and why.
---

This page is generated from the API document, the MCP tools and the CLI commands by ` + "`make generate`" + `, and a test fails when it falls behind them.

An operation that no tool or command reaches is one of two things:

- Human-only: a decision that a person keeps, with the reason under [Why some operations are human-only](#why-some-operations-are-human-only).
- Planned: nobody has built it yet.

A command counts as a person's own hands: a delete that no agent can make over MCP can still be a command.
A tool or command reaches an operation with the role that the operation needs, never with more.
An operation marked "Enterprise only" is missing from the open edition, so a command reaches it only on an Enterprise server.

## Why some operations are human-only

`)
	for _, r := range humanOnly {
		writeRule(&b, r)
	}
	b.WriteString("## Operations\n\nEvery path is under `/api/v1`.\n\n| Operation | MCP tools | CLI commands |\n| --- | --- | --- |\n")
	for _, op := range ops {
		ex := exceptions[op.name()]
		fmt.Fprintf(&b, "| `%s`%s | %s | %s |\n", op.name(), edition(op), reach(op.mcp, ex.mcp)+limit(partly[op.name()]), reach(op.cli, ex.cli))
	}
	b.WriteString("\n## Tools without an operation\n\nThese MCP tools have no API operation of their own.\n\n")
	writeReasons(&b, "Tool", toolsWithoutAnOperation)
	b.WriteString("\n## Commands without an operation\n\nThese CLI commands ask the API for nothing.\n\n")
	writeReasons(&b, "Command", commandsWithoutAnOperation)
	return b.String()
}

func reach(names []string, gap *rule) string {
	switch {
	case len(names) > 0:
		return "`" + strings.Join(names, "`, `") + "`"
	case gap == nil:
		return "Missing"
	case gap == notBuilt:
		return notBuilt.title
	}
	return "Human-only: " + link(gap)
}

func edition(op operation) string {
	if op.enterprise {
		return " (Enterprise only)"
	}
	return ""
}

func limit(r *rule) string {
	if r == nil {
		return ""
	}
	return ", but human-only for " + link(r)
}

func link(r *rule) string { return "[" + r.title + "](#" + anchor(r.title) + ")" }

func writeRule(b *strings.Builder, r *rule) {
	fmt.Fprintf(b, "### %s\n\n%s\n\n", r.title, strings.ReplaceAll(r.why, ". ", ".\n"))
}

func anchor(title string) string {
	return strings.ReplaceAll(strings.ToLower(title), " ", "-")
}

func writeReasons(b *strings.Builder, kind string, reasons map[string]string) {
	fmt.Fprintf(b, "| %s | Why |\n| --- | --- |\n", kind)
	for _, name := range slices.Sorted(maps.Keys(reasons)) {
		fmt.Fprintf(b, "| `%s` | %s |\n", name, reasons[name])
	}
}
