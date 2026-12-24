package skill

import (
	"bytes"
	_ "embed"
	"strings"
)

const (
	Name            = "observebase"
	InvestigateName = "investigate"
)

//go:embed observebase/SKILL.md
var file []byte

//go:embed investigate.md
var investigate string

var body = bodyOf(file)

func File() []byte {
	return bytes.Clone(file)
}

func Body() string {
	return body
}

func Prompt(ask string) string {
	ask = strings.TrimSpace(ask)
	if ask == "" {
		return body
	}
	return body + "\n\n## The ask\n\n" + ask
}

const (
	questionMissing = "The user gave no question with the command. Use the one in their message, or ask for it before you start."
	questionCut     = "Some clients pass on only the first word of a question. When this one looks cut off, use the user's own message, or ask."
)

func Investigate(question string) string {
	question = strings.TrimSpace(question)
	if question == "" {
		return investigate + "\n## The question\n\n" + questionMissing
	}
	return investigate + "\n## The question\n\n" + question + "\n\n" + questionCut
}

func bodyOf(file []byte) string {
	rest, ok := strings.CutPrefix(string(file), "---\n")
	if !ok {
		panic("skill file has no front matter")
	}
	_, after, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		panic("skill file front matter is not closed")
	}
	return strings.TrimLeft(after, "\n")
}
