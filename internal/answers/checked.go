package answers

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	MaxChecked         = 20
	MaxNotChecked      = 8
	MaxNotCheckedRunes = 80
	MaxNotCheckedNote  = 200
)

const (
	NotCheckedUnreachable = "unreachable"
	NotCheckedNoAccess    = "no_access"
	NotCheckedNoMatch     = "no_match"
	NotCheckedTimedOut    = "timed_out"
	NotCheckedOutOfScope  = "out_of_scope"
	NotCheckedNotASource  = "not_a_source"
)

var (
	NotCheckedReasons = []string{NotCheckedUnreachable, NotCheckedNoAccess, NotCheckedNoMatch, NotCheckedTimedOut, NotCheckedOutOfScope, NotCheckedNotASource}
	datasourceUID     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)
)

type NotChecked struct {
	Name       string `json:"name"`
	Datasource string `json:"datasource,omitempty"`
	Reason     string `json:"reason"`
	Note       string `json:"note,omitempty"`
}

type Coverage struct {
	Checked      []string     `json:"checked,omitempty"`
	NotChecked   []NotChecked `json:"not_checked,omitempty"`
	ReadsRefused int          `json:"reads_refused,omitempty"`

	Names map[string]string `json:"-"`
}

type NotCheckedInput struct {
	Name       string `json:"name"`
	Datasource string `json:"datasource"`
	Reason     string `json:"reason"`
	Note       string `json:"note"`
}

func CheckCoverage(checked []string, notChecked []NotCheckedInput) (Coverage, error) {
	switch {
	case len(checked) > MaxChecked:
		return Coverage{}, fmt.Errorf("checked takes at most %d datasources", MaxChecked)
	case len(notChecked) > MaxNotChecked:
		return Coverage{}, fmt.Errorf("not_checked takes at most %d items; merge the minor ones", MaxNotChecked)
	}
	var out Coverage
	for i, uid := range checked {
		uid = strings.TrimSpace(uid)
		if !datasourceUID.MatchString(uid) {
			return Coverage{}, fmt.Errorf("checked[%d] must be a datasource uid from list_datasources", i)
		}
		if !slices.Contains(out.Checked, uid) {
			out.Checked = append(out.Checked, uid)
		}
	}
	for i, raw := range notChecked {
		item, err := checkNotChecked(fmt.Sprintf("not_checked[%d]", i), raw)
		if err != nil {
			return Coverage{}, err
		}
		out.NotChecked = append(out.NotChecked, item)
	}
	return out, nil
}

func checkNotChecked(at string, in NotCheckedInput) (NotChecked, error) {
	name, err := sentence(at+".name", in.Name, MaxNotCheckedRunes)
	if err != nil {
		return NotChecked{}, err
	}
	note, err := sentence(at+".note", in.Note, MaxNotCheckedNote)
	if err != nil {
		return NotChecked{}, err
	}
	uid := strings.TrimSpace(in.Datasource)
	switch {
	case uid != "" && !datasourceUID.MatchString(uid):
		return NotChecked{}, fmt.Errorf("%s.datasource must be a datasource uid from list_datasources", at)
	case name == "" && uid == "":
		return NotChecked{}, fmt.Errorf("%s.name is required: the source or signal not checked, such as payment logs", at)
	case !slices.Contains(NotCheckedReasons, in.Reason):
		return NotChecked{}, fmt.Errorf("%s.reason must be one of %s", at, strings.Join(NotCheckedReasons, ", "))
	}
	return NotChecked{Name: cmp.Or(name, uid), Datasource: uid, Reason: in.Reason, Note: note}, nil
}

func (c Coverage) WithUnfinished(items []NotChecked) Coverage {
	for _, item := range items {
		listed := func(n NotChecked) bool { return n.Datasource == item.Datasource }
		if slices.Contains(c.Checked, item.Datasource) || slices.ContainsFunc(c.NotChecked, listed) || len(c.NotChecked) >= MaxNotChecked {
			continue
		}
		c.NotChecked = append(c.NotChecked, item)
	}
	return c
}

func (c Coverage) datasources() []string {
	uids := slices.Clone(c.Checked)
	for _, n := range c.NotChecked {
		if n.Datasource != "" && !slices.Contains(uids, n.Datasource) {
			uids = append(uids, n.Datasource)
		}
	}
	return uids
}

func (c Coverage) WithNames(readable map[string]string) Coverage {
	c.Names = nil
	for _, uid := range c.datasources() {
		if name, ok := readable[uid]; ok && name != "" {
			if c.Names == nil {
				c.Names = map[string]string{}
			}
			c.Names[uid] = name
		}
	}
	return c
}

func (c Coverage) empty() bool {
	return len(c.Checked) == 0 && len(c.NotChecked) == 0 && c.ReadsRefused == 0
}

func encodeCoverage(c Coverage) ([]byte, error) {
	if c.empty() {
		return nil, nil
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("encode coverage: %w", err)
	}
	return raw, nil
}

func coverageOf(raw []byte) Coverage {
	var c Coverage
	if len(raw) == 0 || json.Unmarshal(raw, &c) != nil {
		return Coverage{}
	}
	return c
}
