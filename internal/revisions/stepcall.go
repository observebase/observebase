package revisions

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/audit"
)

const (
	MaxStepCallBytes = 4096

	stepCallMaskSlack = 4096
	maskedStepMember  = "***"
)

var secretWords = map[string]bool{
	"password": true, "passwd": true, "pwd": true, "secret": true, "token": true, "apikey": true, "authorization": true, "auth": true,
	"cookie": true, "credential": true, "credentials": true, "bearer": true, "session": true,
	"privatekey": true, "accesskey": true, "secretkey": true,
}

var keyQualifiers = map[string]bool{
	"api": true, "private": true, "access": true, "secret": true, "signing": true, "encryption": true, "ssh": true, "master": true, "auth": true,
}

func secretMember(name string) bool {
	words := nameWords(name)
	for i, word := range words {
		if secretWords[word] || (word == "key" && i > 0 && keyQualifiers[words[i-1]]) {
			return true
		}
	}
	return false
}

func nameWords(name string) []string {
	var words []string
	runes := []rune(name)
	start := 0
	flush := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(string(runes[start:end])))
		}
	}
	for i, r := range runes {
		switch {
		case r == '_' || r == '-' || r == '.':
			flush(i)
			start = i + 1
		case i > start && unicode.IsUpper(r) && (unicode.IsLower(runes[i-1]) || (unicode.IsUpper(runes[i-1]) && i+1 < len(runes) && unicode.IsLower(runes[i+1]))):
			flush(i)
			start = i
		}
	}
	flush(len(runes))
	return words
}

func NewStepCall(input, output []byte) StepCall {
	var call StepCall
	call.Input, call.InputTruncated = StepCallText(input)
	if output != nil {
		call.Output, call.OutputTruncated = StepCallText(output)
	}
	return call
}

func MaskedStepCall(input []byte) StepCall {
	text, truncated := cutStepCall(string(input), false)
	return StepCall{Input: text, InputTruncated: truncated}
}

func StepCallText(raw []byte) (string, bool) {
	limit := MaxStepCallBytes + stepCallMaskSlack
	text, full, parsed := compactRedacted(raw, limit)
	truncated := full
	if len(text) > limit {
		text, truncated = text[:runeStartAtOrBefore(text, limit)], true
	}
	if !parsed {
		text = audit.MaskSecrets(validText(text))
	}
	return cutStepCall(text, truncated)
}

func cutStepCall(text string, truncated bool) (string, bool) {
	if len(text) > MaxStepCallBytes {
		return text[:runeStartAtOrBefore(text, MaxStepCallBytes)], true
	}
	return text, truncated
}

func runeStartAtOrBefore(text string, at int) int {
	at = min(at, len(text))
	for at > 0 && at < len(text) && !utf8.RuneStart(text[at]) {
		at--
	}
	return at
}

var errStepCallFull = errors.New("step call text is full")

type callWriter struct {
	dec   *json.Decoder
	out   *bytes.Buffer
	held  int
	limit int
}

type member struct {
	key, head, body string
	str             string
	isStr           bool
}

func compactRedacted(raw []byte, limit int) (string, bool, bool) {
	w := &callWriter{dec: json.NewDecoder(bytes.NewReader(raw)), out: new(bytes.Buffer), limit: limit}
	w.dec.UseNumber()
	_, _, err := w.value()
	if errors.Is(err, errStepCallFull) {
		return w.out.String(), true, true
	}
	if err != nil {
		return string(raw), false, false
	}
	if _, err := w.dec.Token(); !errors.Is(err, io.EOF) {
		return string(raw), false, false
	}
	return w.out.String(), false, true
}

func (w *callWriter) size() int {
	return w.held + w.out.Len()
}

func (w *callWriter) value() (string, bool, error) {
	tok, err := w.dec.Token()
	if err != nil {
		return "", false, err
	}
	switch t := tok.(type) {
	case json.Delim:
		return "", false, w.container(t)
	case string:
		w.text(t)
		return t, true, nil
	case json.Number:
		w.out.WriteString(t.String())
	case bool:
		w.out.WriteString(strconv.FormatBool(t))
	case nil:
		w.out.WriteString("null")
	}
	return "", false, nil
}

func (w *callWriter) container(open json.Delim) error {
	if open == '{' {
		return w.object()
	}
	w.out.WriteByte('[')
	for first := true; w.dec.More(); first = false {
		if w.size() > w.limit {
			return errStepCallFull
		}
		if !first {
			w.out.WriteByte(',')
		}
		if _, _, err := w.value(); err != nil {
			return err
		}
	}
	return w.close(']')
}

func (w *callWriter) close(end byte) error {
	if _, err := w.dec.Token(); err != nil {
		return err
	}
	w.out.WriteByte(end)
	return nil
}

func (w *callWriter) object() error {
	w.out.WriteByte('{')
	var members []member
	var err error
	held := 0
	for w.dec.More() {
		if w.size() > w.limit {
			err = errStepCallFull
			break
		}
		var m member
		m, err = w.member()
		members = append(members, m)
		held += len(m.head) + len(m.body)
		w.held += len(m.head) + len(m.body)
		if err != nil {
			break
		}
	}
	w.held -= held
	w.writeMembers(members, err == nil)
	if err != nil {
		return err
	}
	return w.close('}')
}

func (w *callWriter) member() (member, error) {
	tok, err := w.dec.Token()
	if err != nil {
		return member{}, err
	}
	m := member{}
	m.key, _ = tok.(string)
	parent := w.out
	w.held += parent.Len()
	w.out = new(bytes.Buffer)
	w.text(m.key)
	w.out.WriteByte(':')
	m.head = w.out.String()
	w.out.Reset()
	err = w.memberValue(&m)
	m.body = w.out.String()
	w.held -= parent.Len()
	w.out = parent
	return m, err
}

func (w *callWriter) memberValue(m *member) error {
	if secretMember(m.key) {
		var skipped json.RawMessage
		if err := w.dec.Decode(&skipped); err != nil {
			return err
		}
		w.text(maskedStepMember)
		return nil
	}
	var err error
	m.str, m.isStr, err = w.value()
	return err
}

func (w *callWriter) writeMembers(members []member, whole bool) {
	hidden := pairHidesItsValue(members, whole)
	for i, m := range members {
		if i > 0 {
			w.out.WriteByte(',')
		}
		w.out.WriteString(m.head)
		if hidden && strings.EqualFold(m.key, "value") && (whole || m.isStr) {
			w.text(maskedStepMember)
			continue
		}
		w.out.WriteString(m.body)
	}
}

func pairHidesItsValue(members []member, whole bool) bool {
	named := false
	for _, m := range members {
		if (strings.EqualFold(m.key, "name") || strings.EqualFold(m.key, "key")) && m.isStr {
			named = true
			if secretMember(m.str) {
				return true
			}
		}
	}
	return !whole && !named
}

func (w *callWriter) text(s string) {
	if len(s) > w.limit {
		s = s[:runeStartAtOrBefore(s, w.limit)]
	}
	enc := json.NewEncoder(w.out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(audit.MaskSecrets(s))
	w.out.Truncate(w.out.Len() - 1)
}
