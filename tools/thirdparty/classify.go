package main

import (
	"maps"
	"slices"
	"strings"
)

const unrecognized = "unrecognized"

func licensesOf(texts []text) string {
	ids := map[string]bool{}
	for _, t := range texts {
		if !isNotice(t.file) {
			for _, id := range classify(t.body) {
				ids[id] = true
			}
		}
	}
	return strings.Join(slices.Sorted(maps.Keys(ids)), " AND ")
}

func classify(body string) []string {
	words := strings.Join(strings.Fields(strings.ToLower(body)), " ")
	has := func(phrase string) bool { return strings.Contains(words, phrase) }
	var ids []string
	add := func(id string, found bool) {
		if found {
			ids = append(ids, id)
		}
	}
	add("Apache-2.0", has("apache license") && has("version 2.0"))
	add("MIT", has("permission is hereby granted, free of charge, to any person obtaining a copy"))
	add("ISC", has("permission to use, copy, modify, and/or distribute this software for any purpose") ||
		has("permission to use, copy, modify, and distribute this software for any purpose"))
	if has("redistributions of source code must retain the above copyright notice") {
		endorsement := has("neither the name") || has("endorse or promote products")
		add("BSD-3-Clause", endorsement)
		add("BSD-2-Clause", !endorsement)
	}
	for _, refused := range []string{"gnu general public license", "gnu lesser general public license", "gnu library general public license",
		"gnu affero general public license", "mozilla public license", "server side public license", "business source license"} {
		add(refused, has(refused))
	}
	if len(ids) == 0 {
		return []string{unrecognized}
	}
	return ids
}
