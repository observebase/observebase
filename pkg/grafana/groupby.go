package grafana

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/observebase/observebase/pkg/spec"
)

func (c *converter) groupByVariable(raw map[string]any, path, name string) (spec.Variable, bool) {
	subject := "variable " + name
	ref := c.reg.lookup(raw["datasource"])
	switch {
	case !ref.supported():
		c.dropVariable(subject, path+".datasource", fmt.Sprintf("It groups %s, which is not supported yet.", ref.label()))
		return spec.Variable{}, false
	case ref.src.kind != kindPrometheus:
		c.dropVariable(subject, path+".datasource", "Group-by variables on this datasource are not supported.")
		return spec.Variable{}, false
	}
	v := spec.Variable{Type: spec.GroupByVariable, Datasource: ref.src.ref()}
	if keys := c.groupByDefault(raw, path, subject); len(keys) > 0 {
		v.Default = &spec.Selection{Values: keys, List: true}
	}
	if multi, ok := raw["multi"].(bool); ok && !multi {
		c.note(subject, "A group-by variable here always selects several labels.", path+".multi")
	}
	options, _ := asArray(raw["options"])
	v.Keys = c.listedKeys(options, path+".options", subject, keyRule{
		valid:   spec.IsGroupByKey,
		invalid: "A saved label is not a valid label name, so it is not kept.",
	})
	return v, true
}

func (c *converter) groupByDefault(raw map[string]any, path, subject string) []string {
	current := groupByKeys(raw["current"])
	saved := groupByKeys(raw["defaultValue"])
	picked, at := current, path+".current"
	if len(picked) == 0 {
		picked, at = saved, path+".defaultValue"
	} else if len(saved) > 0 && !slices.Equal(saved, current) {
		c.note(subject, "The saved default selection is not kept: the current selection is the default.", path+".defaultValue")
	}
	valid := make([]string, 0, len(picked))
	for _, key := range picked {
		if !spec.IsGroupByKey(key) {
			c.note(subject, "A saved label is not a valid label name, so it is not kept.", at)
			continue
		}
		valid = append(valid, key)
	}
	if len(valid) > spec.MaxGroupByKeys {
		c.note(subject, fmt.Sprintf("Observebase keeps at most %d saved labels per variable.", spec.MaxGroupByKeys), at)
		valid = valid[:spec.MaxGroupByKeys]
	}
	return valid
}

func groupByKeys(selection any) []string {
	object, _ := asObject(selection)
	var values []string
	switch value := object["value"].(type) {
	case string:
		values = []string{value}
	case []any:
		values = stringList(value)
	}
	var keys []string
	for _, value := range values {
		if value != "" && !slices.Contains(keys, value) {
			keys = append(keys, value)
		}
	}
	return keys
}

func declaredNames(list []any) map[string]bool {
	names := map[string]bool{}
	for _, item := range list {
		if raw, ok := asObject(item); ok {
			names[asString(raw["name"])] = true
		}
	}
	return names
}

func freeVariableName(base string, taken map[string]bool) string {
	for n := 1; ; n++ {
		suffix := "_groupby"
		if n > 1 {
			suffix += strconv.Itoa(n)
		}
		name := base[:min(len(base), maxVariableNameLength-len(suffix))] + suffix
		if !taken[name] {
			taken[name] = true
			return name
		}
	}
}

func (c *converter) adhocGroupBy(raw map[string]any, path string, adhoc spec.Variable, taken map[string]bool) {
	if !truthy(raw["enableGroupBy"]) {
		return
	}
	subject := "variable " + adhoc.Name
	at := path + ".enableGroupBy"
	switch {
	case c.adhocSources[adhoc.Name].kind != kindPrometheus:
		c.note(subject, "Group-by on this datasource is not supported.", at)
		return
	case len(c.vars) >= maxVariables:
		c.note(subject, fmt.Sprintf("An Observebase dashboard holds at most %d variables, so its group-by is not kept.", maxVariables), at)
		return
	}
	name := freeVariableName(adhoc.Name, taken)
	companion := spec.Variable{Name: name, Type: spec.GroupByVariable, Datasource: adhoc.Datasource, Hide: adhoc.Hide, SkipURLSync: adhoc.SkipURLSync}
	for _, key := range adhoc.Keys {
		if spec.IsGroupByKey(key) {
			companion.Keys = append(companion.Keys, key)
		}
	}
	c.vars = append(c.vars, &builtVar{v: companion, path: path})
}
