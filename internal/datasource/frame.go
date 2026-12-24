package datasource

import (
	"math"
	"slices"
	"strings"
)

type FieldType string

const (
	FieldTime   FieldType = "time"
	FieldNumber FieldType = "number"
	FieldString FieldType = "string"
	FieldBool   FieldType = "bool"
	FieldOther  FieldType = "other"
)

type Field struct {
	Name   string    `json:"name"`
	Type   FieldType `json:"type"`
	Values []any     `json:"values"`
}

type Frame struct {
	Name   string            `json:"name,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Fields []Field           `json:"fields"`
	Meta   *FrameMeta        `json:"meta,omitempty"`
}

type FrameMeta struct {
	Truncated        bool     `json:"truncated,omitempty"`
	Partial          bool     `json:"partial,omitempty"`
	Warning          string   `json:"warning,omitempty"`
	Hint             string   `json:"hint,omitempty"`
	UnappliedFilters []string `json:"unapplied_filters,omitempty"`
	RowsTotal        int      `json:"rows_total,omitempty"`
	JobsDone         int64    `json:"jobs_done,omitempty"`
	JobsTotal        int64    `json:"jobs_total,omitempty"`
	InspectedBytes   int64    `json:"inspected_bytes,omitempty"`
	Bytes            int64    `json:"bytes,omitempty"`
}

const maxWarningBytes = 1024

func MarkPartial(frames []Frame, warnings ...string) []Frame {
	if len(frames) == 0 {
		frames = []Frame{{Fields: []Field{}}}
	}
	meta := FrameMeta{}
	if frames[0].Meta != nil {
		meta = *frames[0].Meta
	}
	meta.Partial = true
	meta.Warning = joinWarnings(meta.Warning, warnings...)
	frames[0].Meta = &meta
	return frames
}

func MarkUnapplied(frames []Frame, keys []string) []Frame {
	if len(keys) == 0 {
		return frames
	}
	if len(frames) == 0 {
		frames = []Frame{{Fields: []Field{}}}
	}
	meta := FrameMeta{}
	if frames[0].Meta != nil {
		meta = *frames[0].Meta
	}
	meta.UnappliedFilters = joinKeys(meta.UnappliedFilters, keys)
	frames[0].Meta = &meta
	return frames
}

func joinKeys(have, more []string) []string {
	for _, k := range more {
		if !slices.Contains(have, k) {
			have = append(have, k)
		}
	}
	return have
}

func joinWarnings(have string, more ...string) string {
	for _, w := range more {
		if w == "" || strings.Contains(have, w) || len(have)+len(w)+2 > maxWarningBytes {
			continue
		}
		if have != "" {
			have += "; "
		}
		have += w
	}
	return have
}

func MergeMeta(frames []Frame) FrameMeta {
	var merged FrameMeta
	for _, f := range frames {
		if f.Meta == nil {
			continue
		}
		merged.Truncated = merged.Truncated || f.Meta.Truncated
		merged.Partial = merged.Partial || f.Meta.Partial
		merged.Warning = joinWarnings(merged.Warning, f.Meta.Warning)
		merged.UnappliedFilters = joinKeys(merged.UnappliedFilters, f.Meta.UnappliedFilters)
		if merged.Hint == "" {
			merged.Hint = f.Meta.Hint
		}
		if merged.RowsTotal == 0 {
			merged.RowsTotal = f.Meta.RowsTotal
		}
		merged.JobsDone += f.Meta.JobsDone
		merged.JobsTotal += f.Meta.JobsTotal
		merged.InspectedBytes += f.Meta.InspectedBytes
		merged.Bytes += f.Meta.Bytes
	}
	return merged
}

type NonFinite float64

func (NonFinite) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

func Number(v float64) any {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return NonFinite(v)
	}
	return v
}

func Float(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case NonFinite:
		return float64(n), true
	}
	return 0, false
}

func (f Frame) Rows() int {
	if len(f.Fields) == 0 {
		return 0
	}
	return len(f.Fields[0].Values)
}

func (f Frame) IsSeries() bool {
	if len(f.Fields) < 2 || f.Fields[0].Type != FieldTime {
		return false
	}
	for _, field := range f.Fields[1:] {
		if field.Type != FieldNumber {
			return false
		}
	}
	return true
}

func Points(frames []Frame) int {
	total := 0
	for _, f := range frames {
		total += f.Rows() * max(len(f.Fields)-1, 1)
	}
	return total
}
