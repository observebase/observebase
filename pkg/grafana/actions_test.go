package grafana

import (
	"fmt"
	"strings"
	"testing"
)

func actionPanel(t *testing.T, actions ...string) []byte {
	t.Helper()
	return fieldPanel(t, "stat", `{"actions":[`+strings.Join(actions, ",")+`]}`, "")
}

func fetch(fields string) string {
	return `{"type":"fetch","title":"Go","fetch":{"method":"POST","url":"https://a.example/x"` + fields + `}}`
}

func TestFieldActionsAreConvertedOrLeftOut(t *testing.T) {
	t.Parallel()
	inputs := make([]string, 11)
	for i := range inputs {
		inputs[i] = fmt.Sprintf(`{"key":"k%d","type":"string"}`, i)
	}
	runImports(t, []importCase{
		{name: "a full fetch action", raw: actionPanel(t, `{"type":"fetch","title":" ","confirmation":"Sure?","oneClick":true,"style":{"backgroundColor":"red"},
			"variables":[{"key":"id","name":"Id"},{"key":"id"},{"key":"1x"},{"key":"n","type":"number"}],
			"fetch":{"method":"put","url":"https://a.example/${id}","contentType":"text/plain","body":"{}","headers":[["X-Team","a"],["Content-Type","text/plain"]],"queryParams":[{"name":"q","value":"1"}]}}`),
			lines: []string{"panels[0] stat partial: This action input cannot be kept. [fieldConfig.defaults.actions[0].variables[1] fieldConfig.defaults.actions[0].variables[2] fieldConfig.defaults.actions[0].variables[3]]"},
			at:    map[string]string{"/panels/0/actions": `[{"body":"{}","color":"#F2495C","confirm":"Sure?","contentType":"text/plain","headers":[{"name":"X-Team","value":"a"}],"method":"PUT","oneClick":true,"query":[{"name":"q","value":"1"}],"title":"Run","url":"https://a.example/${id}","variables":[{"key":"id","name":"Id"}]}]`}},
		{name: "unsupported kinds, methods, content types and colors", raw: actionPanel(t,
			`{"type":"custom"}`, `{"fetch":{"method":"TRACE","url":"https://a.example"}}`,
			`{"style":{"backgroundColor":"nope!"},"fetch":{"url":"https://a.example","contentType":"text/xml"}}`),
			lines: []string{"panels[0] stat partial: Only HTTP fetch actions are supported. | This HTTP method is not supported yet. | The color \"nope!\" is not supported yet. | This content type is not supported yet, so JSON is used. [fieldConfig.defaults.actions[0] fieldConfig.defaults.actions[1] fieldConfig.defaults.actions[2].style.backgroundColor fieldConfig.defaults.actions[2]]"}},
		{name: "addresses, bodies and references that cannot be kept", raw: actionPanel(t,
			fetch(`,"url":"http://a.example"`), fetch(`,"body":"`+strings.Repeat("b", 10001)+`"`), fetch(`,"url":"https://a.example/${nope}"`)),
			lines: []string{"panels[0] stat partial: Actions run only against https addresses written out in full. | An action body holds at most 10000 characters, so the action was left out. | This action refers to a variable or value Observebase cannot fill in, so it was left out. [fieldConfig.defaults.actions[0] fieldConfig.defaults.actions[1] fieldConfig.defaults.actions[2]]"}},
		{name: "credentials and bad headers are dropped", raw: actionPanel(t,
			fetch(`,"headers":[["Authorization","Bearer x"],["X-Ok","1"]]`), fetch(`,"headerParams":[["bad name","1"]],"queryParams":[["","x"]]`)),
			lines: []string{"panels[0] stat partial: A credential was left out of this action; Observebase never stores credentials in a dashboard. | A header or query parameter that cannot be kept was left out of this action. [fieldConfig.defaults.actions[0] fieldConfig.defaults.actions[1]]"},
			at:    map[string]string{"/panels/0/actions/0/headers": `[{"name":"X-Ok","value":"1"}]`, "/panels/0/actions/1/headers": "<missing>"}},
		{name: "too many inputs and actions", raw: actionPanel(t, append([]string{`{"fetch":{"url":"https://a.example"},"variables":[` + strings.Join(inputs, ",") + `]}`}, strings.Split(strings.Repeat(fetch("")+"\n", 10), "\n")[:10]...)...),
			lines: []string{"panels[0] stat partial: An action holds at most 10 inputs. | A field holds at most 10 actions. [fieldConfig.defaults.actions[0].variables[10] fieldConfig.defaults.actions[10]]"}},
		{name: "two one-click targets turn one-click off", raw: fieldPanel(t, "stat", `{"actions":[`+fetch("")+`,{"oneClick":true,"fetch":{"url":"https://a.example"}}],"links":[{"title":"l","url":"https://a/${__value.raw}","oneClick":true}]}`, ""),
			lines: []string{"panels[0] stat partial: Only one link or action can open on a single click. [fieldConfig.defaults.actions]"}},
		{name: "one one-click action beside a link that is not a data link keeps one-click", raw: fieldPanel(t, "stat", `{"actions":[{"oneClick":true,"fetch":{"url":"https://a.example"}}],"links":[{"title":"l","url":"https://a/x"}]}`, ""),
			lines: []string{"panels[0] stat imported"},
			at:    map[string]string{"/panels/0/actions": `[{"oneClick":true,"title":"Run","url":"https://a.example"}]`}},
		{name: "actions and data links without one-click stay as they are", raw: fieldPanel(t, "stat", `{"actions":[`+fetch("")+`],"links":[{"title":"l","url":"https://a/${__value.raw}"}]}`, ""),
			lines: []string{"panels[0] stat imported"},
			at:    map[string]string{"/panels/0/links": `[{"title":"l","url":"https://a/${__value.raw}"}]`}},
		{name: "inputs that are not objects or have long names", raw: actionPanel(t, `{"fetch":{"url":"https://a.example"},"variables":[5,{"key":"k","name":"`+strings.Repeat("n", 101)+`"}]}`),
			lines: []string{"panels[0] stat partial: This action input cannot be kept. [fieldConfig.defaults.actions[0].variables[0] fieldConfig.defaults.actions[0].variables[1]]"},
			at:    map[string]string{"/panels/0/actions": `[{"title":"Run","url":"https://a.example"}]`}},
		{name: "too many headers", raw: actionPanel(t, fetch(`,"headers":[`+strings.TrimSuffix(strings.Repeat(`["X-A","1"],`, 11), ",")+`]`)),
			lines: []string{"panels[0] stat partial: This action cannot be kept as written, so it was left out. [fieldConfig.defaults.actions[0]]"},
			at:    map[string]string{"/panels/0/actions": "<missing>"}},
		{name: "headers that fail in two rounds leave the action out", raw: actionPanel(t, fetch(`,"headers":[["bad name","1"],["Authorization","x"],["X-Ok","1"]]`)),
			lines: []string{"panels[0] stat partial: A header or query parameter that cannot be kept was left out of this action. | A credential was left out of this action; Observebase never stores credentials in a dashboard. | This action cannot be kept as written, so it was left out. [fieldConfig.defaults.actions[0]]"},
			at:    map[string]string{"/panels/0/actions": "<missing>"}},
		{name: "an action may refer to a dashboard variable", raw: dashboardWith(t, `{"templating":{"list":[{"name":"a","type":"custom","query":"x"}]},"panels":[{"id":1,"type":"stat","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}],
			"fieldConfig":{"defaults":{"actions":[`+fetch(`,"url":"https://a.example/${a}"`)+`]},"overrides":[]}}]}`),
			lines: []string{"panels[0] stat imported"},
			at:    map[string]string{"/panels/0/actions": `[{"title":"Go","url":"https://a.example/${a}"}]`}},
	})
}
