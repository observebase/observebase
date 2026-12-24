import asyncio
import io
import json
import shlex
import urllib.error
import urllib.request
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest

from observebase_bench import grafana, grafana_merge as merge, grafana_summary, grafana_write, model_call
from observebase_bench.atif import Usage


def run(coroutine):
    return asyncio.run(coroutine)


def test_the_curl_command_reads_the_body_from_a_file_and_prints_the_status():
    command = grafana.curl_command("POST", "http://grafana:3000/api/x?a=b c", {"Accept": "application/json"}, "/tmp/body.json")
    assert shlex.split(command) == [
        "curl", "-sS", "--max-time", "60", "-X", "POST", "-H", "Accept: application/json",
        "--data-binary", "@/tmp/body.json",
        "-w", "\n%{http_code}", "http://grafana:3000/api/x?a=b c",
    ]


def test_curl_output_splits_into_status_and_body():
    assert grafana.split_curl_output('{"a": 1}\n200') == (200, b'{"a": 1}')
    with pytest.raises(grafana.GrafanaError, match="curl printed no status"):
        grafana.split_curl_output("connection refused")


class Container:
    def __init__(self, replies: list[SimpleNamespace]):
        self.replies = replies
        self.commands: list[str] = []
        self.uploads: list[tuple[bytes, str]] = []

    async def exec(self, command: str, **_: Any):
        self.commands.append(command)
        return self.replies.pop(0)

    async def upload_file(self, source: Path, target: str) -> None:
        self.uploads.append((Path(source).read_bytes(), target))


def test_the_container_transport_uploads_the_body_runs_curl_and_removes_the_file():
    container = Container([SimpleNamespace(return_code=0, stdout="{}\n201", stderr="")])
    send = grafana.container_transport(container)
    assert run(send("POST", "http://grafana/api/dashboards/db", {}, b'{"x": 1}')) == (201, b"{}")
    (body, target), = container.uploads
    command, = container.commands
    assert body == b'{"x": 1}' and f"--data-binary @{target}" in command
    assert command.endswith(f"; rm -f {target}")


def test_the_container_transport_reports_a_curl_that_failed_with_no_output():
    container = Container([SimpleNamespace(return_code=7, stdout="", stderr="could not resolve host")])
    with pytest.raises(grafana.GrafanaError, match="curl failed in the task container: could not resolve host"):
        run(grafana.container_transport(container)("GET", "http://grafana/api/search", {}, None))


class Reply(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


class FakeGrafana:
    def __init__(self, routes: dict[tuple[str, str], tuple[int, Any]]):
        self.routes = routes
        self.sent: list[tuple[str, str, dict[str, str], Any]] = []

    async def __call__(self, method: str, url: str, headers: dict[str, str], body: bytes | None) -> tuple[int, bytes]:
        path = url.removeprefix("http://grafana")
        self.sent.append((method, path, headers, None if body is None else json.loads(body)))
        status, reply = self.routes[(method, path)]
        return status, reply if isinstance(reply, bytes) else json.dumps(reply).encode()


DATASOURCES = [
    {"uid": "prom-a", "name": "Prom A", "type": "prometheus", "id": 1, "url": "http://prometheus:9090", "access": "proxy", "isDefault": False},
    {"uid": "prom-b", "name": "Prom B", "type": "prometheus", "isDefault": True},
    {"uid": "loki", "name": "Loki", "type": "loki", "url": ""},
    {"uid": "pg", "name": "Postgres", "type": "postgres"},
]


def test_the_grafana_client_reads_datasources_and_every_dashboard_with_a_uid():
    transport = FakeGrafana(
        {
            ("GET", "/api/datasources"): (200, DATASOURCES),
            ("GET", "/api/search?type=dash-db&limit=5000"): (200, [{"uid": "a b"}, {"title": "no uid"}]),
            ("GET", "/api/dashboards/uid/a%20b"): (200, {"dashboard": {"uid": "a b", "title": "Checkout"}, "meta": {}}),
        }
    )
    state = run(grafana.read_state(grafana.GrafanaClient("http://grafana/", transport)))
    assert state.datasources == DATASOURCES
    assert state.dashboard_by_uid("a b")["dashboard"]["title"] == "Checkout"
    assert state.dashboard_by_uid("missing") is None


def test_the_grafana_client_saves_into_a_folder_and_raises_on_an_error_status():
    transport = FakeGrafana(
        {
            ("POST", "/api/dashboards/db"): (200, b""),
            ("GET", "/api/datasources"): (500, b"boom"),
            ("GET", "/api/dashboards/uid/x"): (0, b"no status"),
        }
    )
    client = grafana.GrafanaClient("http://grafana", transport)
    assert run(client.save_dashboard({"title": "T"}, "folder-1", "msg")) == {}
    assert run(client.save_dashboard({"title": "T"}, None, "msg")) == {}
    assert transport.sent[0][3] == {"dashboard": {"title": "T"}, "overwrite": True, "message": "msg", "folderUid": "folder-1"}
    assert "folderUid" not in transport.sent[1][3]
    assert transport.sent[0][2] == {"Accept": "application/json", "Content-Type": "application/json"}
    with pytest.raises(grafana.GrafanaError, match="HTTP 500: boom") as caught:
        run(client.datasources())
    assert (caught.value.status, caught.value.body) == (500, "boom")
    with pytest.raises(grafana.GrafanaError, match="HTTP 0"):
        run(client.dashboard("x"))


@pytest.mark.parametrize(
    ("reply", "parsed"),
    [({"results": {}}, {"results": {}}), (b"not json", {"message": "not json"}), ([1, 2], {"message": "[1, 2]"})],
)
def test_a_grafana_query_returns_the_status_and_an_object_whatever_the_reply(reply, parsed):
    transport = FakeGrafana({("POST", "/api/ds/query"): (400, reply)})
    assert run(grafana.GrafanaClient("http://grafana", transport).query({"queries": []})) == (400, parsed)


def test_grafana_uids_map_to_the_store_of_their_type_once_each():
    datasources = [
        *DATASOURCES,
        {"uid": "prometheus", "name": "  ", "type": "prometheus"},
        {"uid": "x" * 101, "name": 7, "type": "loki"},
        {"uid": "Prom A", "name": "dup", "type": "tempo"},
        *({"uid": f"t{n}", "type": "tempo"} for n in range(25)),
    ]
    mapped = grafana.grafana_uids_by_type(datasources)
    assert mapped["prometheus"] == ["prom-a", "Prom A", "prom-b", "Prom B"]
    assert mapped["loki"] == ["Loki"]
    assert mapped["tempo"] == ["dup", *(f"t{n}" for n in range(19))]
    assert grafana.grafana_uids_by_type([]) == {}


def test_each_store_maps_to_the_default_grafana_datasource_of_its_type():
    assert grafana.datasource_map(DATASOURCES) == {
        "prometheus": {"uid": "prom-b", "type": "prometheus", "name": "Prom B"},
        "loki": {"uid": "loki", "type": "loki", "name": "Loki"},
    }


STATE = grafana.GrafanaState(
    datasources=DATASOURCES[:1],
    dashboards=[
        {"dashboard": {"uid": "d1", "title": "Checkout", "tags": ["shop", "slo"]}, "meta": {"folderTitle": "Teams"}},
        {"dashboard": {"uid": "d2", "title": "Cart"}},
    ],
)


def test_a_grafana_question_carries_the_datasources_and_the_imported_dashboards():
    prompt = grafana.question_prompt("  Which datasource is default?  ", STATE, {"d1": "dash-1"})
    assert prompt.startswith("Which datasource is default?\n\nContext from the Grafana instance")
    assert "- name Prom A, type prometheus, uid prom-a, id 1, url http://prometheus:9090, access proxy, isDefault False" in prompt
    assert "- title Checkout; uid d1; folder Teams; tags shop, slo (imported here as dashboard dash-1)" in prompt
    assert prompt.endswith("- title Cart; uid d2")
    assert "Grafana has no dashboards." in grafana.question_prompt("Q", grafana.GrafanaState([], []), {})


def test_a_grafana_note_is_cut_short_to_fit_the_prompt_limit():
    prompt = grafana.question_prompt("Q", STATE, {}, limit=400)
    assert len(prompt) <= 400 and prompt.endswith("- (cut short)")
    assert grafana.question_prompt("Q" * 3900, STATE, {}) == "Q" * 3900


def spec(panels: list[dict[str, Any]], variables: list[dict[str, Any]] | None = None, **extra: Any) -> dict[str, Any]:
    return {"title": "Shop", "panels": panels, "variables": variables or [], **extra}


BEFORE = spec(
    [
        {"id": "p1", "type": "timeseries", "title": "Errors", "gridPos": {"x": 0}},
        {"id": "p2", "type": "row", "title": "Row", "panels": [{"id": "p3", "type": "stat", "title": "Latency"}]},
        {"id": "p4", "type": "stat", "title": "Gone"},
    ],
    [{"name": "env", "query": "a"}, {"name": "old"}],
)
AFTER = spec(
    [
        {"id": "p1", "type": "timeseries", "title": "Errors", "gridPos": {"x": 12}},
        {"id": "p2", "type": "row", "title": "Row", "panels": [{"id": "p3", "type": "stat", "title": "Latency p99"}]},
        {"id": "new-row", "type": "row", "title": "Added row", "panels": [{"id": "n1", "type": "table", "title": "New"}]},
    ],
    [{"name": "env", "query": "b"}, {"name": "region"}],
)


def test_spec_changes_ignore_positions_and_rows_added_by_the_run():
    changes = merge.spec_changes(BEFORE, AFTER)
    assert [panel["id"] for panel in changes.added_panels] == ["n1"]
    assert [(old["title"], new["title"]) for old, new in changes.changed_panels] == [("Latency", "Latency p99")]
    assert [panel["id"] for panel in changes.removed_panels] == ["p4"]
    assert [variable["name"] for variable in changes.added_variables] == ["region"]
    assert [(old["query"], new["query"]) for old, new in changes.changed_variables] == [("a", "b")]
    assert [variable["name"] for variable in changes.removed_variables] == ["old"]
    assert (changes.written_panel_ids, changes.written_variable_names) == (["n1", "p3"], ["region", "env"])
    assert merge.spec_changes(None, AFTER).written_panel_ids == ["p1", "p3", "n1"]


@pytest.mark.parametrize(("spec_id", "grafana_id"), [("p12", 12), ("p", None), ("panel-3", None), ("p3x", None)])
def test_only_imported_panel_ids_carry_a_grafana_id(spec_id, grafana_id):
    assert merge.grafana_id_of(spec_id) == grafana_id


GRAFANA_DASHBOARD = {
    "uid": "shop",
    "title": "Shop",
    "panels": [
        {"id": 1, "type": "timeseries", "title": "Errors", "gridPos": {"h": 8, "w": 12, "x": 0, "y": 0}},
        {"id": 2, "type": "row", "title": "Row", "gridPos": {"h": 1, "w": 24, "x": 0, "y": 8}, "panels": [{"id": 3, "type": "stat", "title": "Latency", "gridPos": {"h": 4, "w": 6, "x": 0, "y": 9}}]},
        {"id": 4, "type": "stat", "title": "Gone", "gridPos": {"h": 4, "w": 6, "x": 0, "y": 9}},
    ],
    "templating": {"list": [{"name": "env", "query": "a"}, {"name": "old"}]},
    "annotations": {"list": [{"name": "Deploys", "enable": False}]},
}


def test_merging_places_changed_panels_in_place_adds_new_ones_below_and_removes_the_rest():
    changes = merge.spec_changes(BEFORE, AFTER)
    parts = merge.ModelParts(
        panels={"p3": {"type": "stat", "title": "Latency p99", "id": 99, "gridPos": {"x": 5}}, "n1": {"type": "table", "title": "New", "gridPos": {"w": 30, "h": 3}}, "p1": {"title": "ignored"}},
        variables=[{"name": "env", "query": "b"}, {"name": "unwanted"}],
        annotations=[{"name": "Deploys", "enable": True}, {"name": "Alerts"}],
    )
    result = merge.merge_dashboard(GRAFANA_DASHBOARD, AFTER, changes, parts)
    panels = result.dashboard["panels"]
    assert [panel["id"] for panel in panels] == [1, 2, 4]
    assert panels[1]["panels"] == [{"type": "stat", "title": "Latency p99", "id": 3, "gridPos": {"h": 4, "w": 6, "x": 0, "y": 9}}]
    assert panels[2] == {"type": "table", "title": "New", "id": 4, "gridPos": {"h": 3, "w": 12, "x": 0, "y": 9}}
    assert result.placed == {"p3": 3, "n1": 4}
    assert (result.missing, result.ignored) == (["variable region"], ["p1", "variable unwanted"])
    assert result.dashboard["templating"]["list"] == [{"name": "env", "query": "b"}]
    assert result.dashboard["annotations"]["list"] == [{"name": "Deploys", "enable": True}, {"name": "Alerts"}]
    assert GRAFANA_DASHBOARD["panels"][2]["title"] == "Gone"


def test_merging_keeps_a_replaced_row_its_children_and_adds_a_panel_grafana_lost():
    before = spec([{"id": "p2", "type": "row", "title": "Row"}, {"id": "p7", "type": "stat", "title": "Lost"}, {"id": "p1", "title": "Errors"}])
    after = spec([{"id": "p2", "type": "row", "title": "Renamed"}, {"id": "p7", "type": "stat", "title": "Found"}, {"id": "p1", "title": "Errors 2"}])
    parts = merge.ModelParts(panels={"p2": {"type": "row", "title": "Renamed"}, "p7": {"type": "stat", "title": "Found", "gridPos": {"w": 24, "h": 2}}})
    result = merge.merge_dashboard(GRAFANA_DASHBOARD, after, merge.spec_changes(before, after), parts)
    row = result.dashboard["panels"][1]
    assert (row["title"], row["gridPos"], row["panels"]) == ("Renamed", GRAFANA_DASHBOARD["panels"][1]["gridPos"], GRAFANA_DASHBOARD["panels"][1]["panels"])
    assert result.dashboard["panels"][-1]["gridPos"] == {"h": 2, "w": 24, "x": 0, "y": 13}
    assert result.missing == ["p1"]


def test_merging_into_no_dashboard_starts_a_new_one_from_the_spec_and_wraps_rows_of_panels():
    after = spec([{"id": f"n{n}"} for n in range(3)], time={"from": "now-1h", "to": "now"}, description="About", tags=["a"])
    parts = merge.ModelParts(panels={f"n{n}": {"title": str(n)} for n in range(3)})
    result = merge.merge_dashboard(None, after, merge.spec_changes(None, after), parts)
    dashboard = result.dashboard
    assert {key: dashboard[key] for key in ("title", "schemaVersion", "time", "description", "tags")} == {"title": "Shop", "schemaVersion": 39, "time": {"from": "now-1h", "to": "now"}, "description": "About", "tags": ["a"]}
    assert [(panel["id"], panel["gridPos"]) for panel in dashboard["panels"]] == [
        (1, {"h": 8, "w": 12, "x": 0, "y": 0}),
        (2, {"h": 8, "w": 12, "x": 12, "y": 0}),
        (3, {"h": 8, "w": 12, "x": 0, "y": 8}),
    ]
    assert merge.new_dashboard({"title": "T"})["time"] == {"from": "now-6h", "to": "now"}


def test_model_parts_are_read_from_the_json_object_in_a_reply():
    parts = merge.parse_parts('Here:\n```json\n{"panels": [{"spec_id": "p1", "panel": {"type": "stat"}}], "variables": [{"name": "env"}]}\n```')
    assert (parts.panels, parts.variables, parts.annotations) == ({"p1": {"type": "stat"}}, [{"name": "env"}], [])


@pytest.mark.parametrize(
    ("text", "message"),
    [
        ("no json here", "holds no JSON object"),
        ("{not json}", "does not parse"),
        ('{"panels": {}}', "panels must be a list"),
        ('{"panels": [{"spec_id": 1, "panel": {}}]}', "string spec_id"),
        ('{"variables": [{"label": "x"}]}', "variables must be a list of objects with a name"),
        ('{"annotations": "none"}', "annotations must be a list"),
    ],
)
def test_a_reply_that_is_not_the_parts_object_is_refused(text, message):
    with pytest.raises(merge.PartsError, match=message):
        merge.parse_parts(text)


def test_a_save_is_described_panel_by_panel_with_variables_annotations_and_other_settings():
    saved = {
        "uid": "shop",
        "title": "Shop",
        "refresh": "1m",
        "version": 9,
        "panels": [
            {"id": 1, "type": "timeseries", "title": "Errors", "gridPos": {"h": 8, "w": 12, "x": 0, "y": 0}},
            {"id": 2, "type": "row", "title": "Row", "gridPos": {"h": 1, "w": 24, "x": 0, "y": 8}, "panels": [{"id": 3, "type": "stat", "title": "Latency p99", "datasource": {"uid": "prom"}, "targets": [{"expr": "histogram_quantile(0.99,\n  rate(x[5m]))"}, "bad"]}]},
            {"id": 5, "title": "", "targets": [{"datasource": "loki", "expr": "{app=\"cart\"}"}, {"query": {"query": "q" * 301}}]},
        ],
        "templating": {"list": [{"name": "env", "type": "query", "query": "b"}, {"name": "region", "datasource": {"type": "prometheus"}, "definition": "x"}]},
        "annotations": {"list": [{"name": "Grafana", "builtIn": 1}, {"name": "Deploys", "target": {"expr": "deploys"}}]},
    }
    assert grafana_summary.describe_save(GRAFANA_DASHBOARD, saved).splitlines() == [
        'Saved the Grafana dashboard "Shop" (uid shop).',
        'Panels added: "untitled" (panel), querying loki: `{app="cart"}`; `' + "q" * 300 + "...`.",
        'Panels changed: "Row" (row); "Latency p99" (stat), querying prom: `histogram_quantile(0.99, rate(x[5m]))`.',
        'Panels removed: "Gone".',
        'Panels left exactly as they were: "Errors".',
        'Variables added: "region" (prometheus).',
        'Variables changed: "env" (query): `b`.',
        'Variables removed: "old".',
        'Annotations changed: "Deploys": `deploys`.',
        "Other dashboard settings changed: refresh.",
    ]


def test_a_new_dashboard_is_described_as_created_and_an_unchanged_one_says_so():
    assert grafana_summary.describe_save(None, {"panels": [{"id": 1, "type": "stat"}]}) == 'Created the Grafana dashboard "untitled" (uid ) with 1 panels.\nPanels added: "untitled" (stat).'
    assert grafana_summary.describe_save({"uid": "u", "version": 1}, {"uid": "u", "version": 2}).endswith("No other dashboard setting changed.")


VARIABLES = [
    {"name": "env", "current": {"value": "prod"}},
    {"name": "pods", "current": {"value": ["a", "b"]}},
    {"name": "all", "current": {"value": ["$__all"]}, "allValue": ".*"},
    {"name": "allnone", "current": {"value": "$__all"}},
    {"name": "picked", "current": {}, "options": [{"value": "x"}, {"value": "y", "selected": True}]},
    {"name": "first", "options": [{"value": "x"}]},
    {"name": "custom", "type": "custom", "query": " one , two"},
    {"name": "empty", "current": {"value": ""}},
]


@pytest.mark.parametrize(
    ("text", "result"),
    [
        ('up{env="$env"}', 'up{env="prod"}'),
        ('up{pod=~"${pods:regex}"}', 'up{pod=~"a|b"}'),
        ("[[all]] $allnone", ".* .+"),
        ("$picked $first $custom $empty $unknown", "y x one .+ .+"),
        ("rate(x[$__rate_interval]) ${__from}", "rate(x[$__rate_interval]) ${__from}"),
    ],
)
def test_variables_are_interpolated_with_their_current_value_for_the_check(text, result):
    assert grafana_write.interpolate(text, VARIABLES) == result


def test_panel_queries_resolve_datasources_and_skip_what_cannot_run():
    dashboard = {"templating": {"list": [{"name": "ds", "current": {"value": "prom-b"}}]}}
    panel = {
        "datasource": {"type": "prometheus", "uid": "${ds}"},
        "targets": [
            {"expr": "up", "refId": "Q"},
            {"expr": "hidden", "hide": True},
            {"expr": "down", "datasource": "loki"},
            {"expr": "x", "datasource": {"uid": "$missing"}},
            {"expr": "y", "datasource": {"uid": "-- Grafana --"}},
            {"expr": "z", "datasource": {"type": "loki"}},
        ],
    }
    assert grafana_write.panel_queries(panel, dashboard) == [
        {"expr": "up", "refId": "Q", "datasource": {"uid": "prom-b", "type": "prometheus"}, "intervalMs": 15000, "maxDataPoints": 500},
        {"expr": "down", "datasource": {"uid": "loki"}, "refId": "C", "intervalMs": 15000, "maxDataPoints": 500},
    ]


@pytest.mark.parametrize(
    ("status", "response", "failures"),
    [
        (200, {"results": {"A": {"status": 200}, "B": {"error": "parse error"}}}, ["B: parse error"]),
        (200, {"results": {"A": {"status": 502}}}, ["A: HTTP 502"]),
        (400, {"message": "bad request"}, ["HTTP 400: bad request"]),
        (500, {}, ["HTTP 500: the query failed"]),
    ],
)
def test_query_failures_name_each_failing_ref_id_or_the_http_status(status, response, failures):
    assert grafana_write.query_failures(status, response, ["A", "B"][: 2 if "B" in str(response) else 1]) == failures


def test_the_check_window_is_the_six_hours_before_the_scenario_time():
    assert grafana_write.check_range("2026-11-20T10:00:00Z") == {"from": "1795147200000", "to": "1795168800000"}
    assert grafana_write.check_range(None) == {"from": "now-6h", "to": "now"}


def test_the_write_request_lists_the_changed_parts_with_their_current_grafana_json():
    changes = merge.spec_changes(BEFORE, AFTER)
    text = grafana_write.request_text("Add a panel.", DATASOURCES[:1], GRAFANA_DASHBOARD, AFTER, changes)
    request = json.loads(text.removeprefix("Write these parts as Grafana JSON.\n"))
    assert request["changed_panels"][0]["grafana"] == GRAFANA_DASHBOARD["panels"][1]["panels"][0]
    assert request["changed_variables"][0]["grafana"] == {"name": "env", "query": "a"}
    assert (request["removed_panels"], request["removed_variables"]) == (["p4"], ["old"])
    assert request["spec_datasource_to_grafana"] == {"prometheus": {"uid": "prom-a", "type": "prometheus", "name": "Prom A"}}
    none = json.loads(grafana_write.request_text("x", [], None, AFTER, merge.spec_changes(None, AFTER)).split("\n", 1)[1])
    assert none["grafana_dashboard"] is None


def reply(text: str, cost: float = 0.01) -> model_call.ModelReply:
    return model_call.ModelReply(text=text, usage=Usage(input_tokens=10, output_tokens=5, cost_usd=cost, model_calls=1), request={"n": 1}, response={"ok": True})


class Writer:
    def __init__(self, replies: list[Any], routes: dict[tuple[str, str], tuple[int, Any]]):
        self.replies = replies
        self.transport = FakeGrafana(routes)
        self.messages: list[list[dict[str, str]]] = []
        self.calls: list[int] = []

    async def call(self, system: str, messages: list[dict[str, str]]) -> model_call.ModelReply:
        assert system == grafana_write.SYSTEM
        self.messages.append(list(messages))
        found = self.replies.pop(0)
        if isinstance(found, Exception):
            raise found
        return found

    def write(self, original: dict[str, Any] | None, before: dict[str, Any] | None, after: dict[str, Any]) -> grafana_write.WriteBack:
        return run(
            grafana_write.write_back(
                call=self.call,
                client=grafana.GrafanaClient("http://grafana", self.transport),
                instruction="Change the dashboard.",
                datasources=DATASOURCES,
                original=original,
                meta={"folderUid": "f1"},
                before_spec=before,
                after_spec=after,
                window={"from": "0", "to": "1"},
                state=grafana_write.WriteBack(),
                on_reply=lambda number, _: self.calls.append(number),
            )
        )


EDIT_BEFORE = spec([{"id": "p1", "title": "Errors"}])
EDIT_AFTER = spec([{"id": "p1", "title": "Errors by route"}])
EDITED_PANEL = {"type": "timeseries", "title": "Errors by route", "datasource": {"uid": "prom-b"}, "targets": [{"refId": "A", "expr": "sum(rate(errors[5m]))"}]}
ORIGINAL = {"uid": "shop", "title": "Shop", "panels": [{"id": 1, "type": "timeseries", "title": "Errors", "gridPos": {"h": 8, "w": 12, "x": 0, "y": 0}}]}


def saved_routes(query: tuple[int, Any]) -> dict[tuple[str, str], tuple[int, Any]]:
    readback = {**ORIGINAL, "panels": [{**EDITED_PANEL, "id": 1, "gridPos": ORIGINAL["panels"][0]["gridPos"]}]}
    return {
        ("POST", "/api/dashboards/db"): (200, {"uid": "shop"}),
        ("GET", "/api/dashboards/uid/shop"): (200, {"dashboard": readback}),
        ("POST", "/api/ds/query"): query,
    }


def test_the_write_back_retries_once_after_an_unreadable_reply_and_then_saves_and_checks():
    parts = json.dumps({"panels": [{"spec_id": "p1", "panel": EDITED_PANEL}]})
    writer = Writer([reply("I cannot."), reply(parts)], saved_routes((200, {"results": {"A": {"status": 200}}})))
    state = writer.write(ORIGINAL, EDIT_BEFORE, EDIT_AFTER)
    assert (state.calls, state.saved_uid, state.error, writer.calls) == (2, "shop", None, [1, 2])
    assert state.usage.cost_usd == pytest.approx(0.02)
    assert state.attempts == [
        {"attempt": 1, "parse_error": "the reply holds no JSON object"},
        {"attempt": 2, "placed": {"p1": 1}, "missing": [], "ignored": [], "saved": True, "failures": {}},
    ]
    assert writer.messages[1][-1]["content"].startswith("Grafana could not use the parts you wrote:\n- the reply could not be read")
    assert 'Panels changed: "Errors by route" (timeseries)' in state.summary
    save = next(sent for sent in writer.transport.sent if sent[1] == "/api/dashboards/db")[3]
    assert (save["folderUid"], save["dashboard"]["uid"], save["dashboard"]["panels"][0]["id"]) == ("f1", "shop", 1)
    assert state.outcome()["usage"] == {"input_tokens": 20, "output_tokens": 10, "cache_read_tokens": 0, "cache_write_tokens": 0, "cost_usd": pytest.approx(0.02)}


def test_the_write_back_sends_failing_queries_back_once_and_stops_after_the_second_reply():
    parts = json.dumps({"panels": [{"spec_id": "p1", "panel": EDITED_PANEL}]})
    writer = Writer([reply(parts), reply(parts)], saved_routes((400, {"results": {"A": {"error": "unknown metric"}}})))
    state = writer.write(ORIGINAL, EDIT_BEFORE, EDIT_AFTER)
    assert state.calls == 2
    assert [attempt["failures"] for attempt in state.attempts] == [{"p1": ["A: unknown metric"]}] * 2
    assert "- panel p1: A: unknown metric" in writer.messages[1][-1]["content"]


def test_the_write_back_saves_nothing_when_the_parts_change_nothing():
    unchanged = {key: value for key, value in ORIGINAL["panels"][0].items() if key not in ("id", "gridPos")}
    writer = Writer([reply(json.dumps({"panels": [{"spec_id": "p1", "panel": unchanged}]}))], {})
    state = writer.write(ORIGINAL, EDIT_BEFORE, EDIT_AFTER)
    assert (state.attempts, state.saved_uid, writer.transport.sent) == ([{"attempt": 1, "placed": {"p1": 1}, "missing": [], "ignored": [], "saved": False}], None, [])


def test_the_write_back_records_a_failed_model_call_or_grafana_save():
    failed = Writer([model_call.ModelCallError("the model API could not be reached")], {}).write(ORIGINAL, EDIT_BEFORE, EDIT_AFTER)
    assert (failed.calls, failed.error) == (0, "the model API could not be reached")
    writer = Writer([reply(json.dumps({"panels": [{"spec_id": "p1", "panel": EDITED_PANEL}]}))], {("POST", "/api/dashboards/db"): (403, b"denied")})
    state = writer.write(ORIGINAL, EDIT_BEFORE, EDIT_AFTER)
    assert state.error == "Grafana answered HTTP 403: denied"
    assert state.attempts[0]["grafana_error"] == state.error


def test_a_new_dashboard_is_saved_without_a_uid_and_a_missing_part_is_asked_for_again():
    after = spec([{"id": "n1"}, {"id": "n2"}])
    routes = {
        ("POST", "/api/dashboards/db"): (200, {"uid": "new-uid"}),
        ("GET", "/api/dashboards/uid/new-uid"): (200, {"dashboard": {"uid": "new-uid", "panels": [{"id": 1, "title": "One"}]}}),
    }
    only_one = json.dumps({"panels": [{"spec_id": "n1", "panel": {"title": "One"}}]})
    writer = Writer([reply(only_one), reply(only_one)], routes)
    state = writer.write(None, None, after)
    assert state.saved_uid == "new-uid"
    assert "uid" not in writer.transport.sent[0][3]["dashboard"]
    assert state.attempts[0]["missing"] == ["n2"]
    assert "- no part was written for n2" in writer.messages[1][-1]["content"]
    assert (len(state.attempts), state.attempts[1]["failures"], state.attempts[1]["missing"]) == (2, {}, ["n2"])


def test_check_panels_reports_a_placed_panel_the_saved_dashboard_lost():
    client = grafana.GrafanaClient("http://grafana", FakeGrafana({}))
    assert run(grafana_write.check_panels(client, {"panels": []}, {"p1": 1}, {})) == {"p1": ["the saved dashboard has no such panel"]}


def test_model_requests_follow_each_provider_shape():
    messages = [{"role": "user", "content": "hi"}]
    assert model_call.anthropic_request("m", "sys", messages) == {"model": "m", "max_tokens": 16000, "system": "sys", "messages": messages}
    assert model_call.openai_request("m", "sys", messages) == {"model": "m", "messages": [{"role": "system", "content": "sys"}, *messages]}


def test_model_replies_are_read_into_text_and_usage():
    text, usage = model_call.anthropic_reply(
        {"content": [{"type": "text", "text": "a"}, {"type": "thinking"}, {"type": "text", "text": "b"}], "usage": {"input_tokens": 3, "output_tokens": 4, "cache_read_input_tokens": 5, "cache_creation_input_tokens": None}}
    )
    assert (text, usage) == ("ab", Usage(input_tokens=3, output_tokens=4, cache_read_tokens=5, model_calls=1))
    text, usage = model_call.openai_reply({"choices": [{"message": {"content": "c"}}], "usage": {"prompt_tokens": 10, "completion_tokens": 2, "prompt_tokens_details": {"cached_tokens": 4}}})
    assert (text, usage) == ("c", Usage(input_tokens=6, output_tokens=2, cache_read_tokens=4, model_calls=1))
    with pytest.raises(model_call.ModelCallError, match="refused"):
        model_call.anthropic_reply({"stop_reason": "refusal"})
    with pytest.raises(model_call.ModelCallError, match="no choice"):
        model_call.openai_reply({})


@pytest.mark.parametrize(
    ("provider", "url", "header", "value", "response"),
    [
        ("anthropic", model_call.ANTHROPIC_URL, "X-api-key", "key", {"content": [{"type": "text", "text": "ok"}]}),
        ("openai", model_call.OPENAI_URL, "Authorization", "Bearer key", {"choices": [{"message": {"content": "ok"}}]}),
    ],
)
def test_a_model_call_sends_the_key_only_in_its_header(monkeypatch, provider, url, header, value, response):
    sent = []

    def urlopen(request, timeout):
        sent.append((request, timeout))
        return Reply(json.dumps(response).encode())

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    answer = model_call.call_model(provider, "m", "key", "sys", [{"role": "user", "content": "q"}], 42)
    request, timeout = sent[0]
    assert (answer.text, answer.response, request.full_url, timeout) == ("ok", response, url, 42)
    assert request.get_header(header) == value
    assert "key" not in request.data.decode()


@pytest.mark.parametrize(
    ("error", "message"),
    [
        (urllib.error.HTTPError("u", 429, "Too Many", {}, io.BytesIO(b"slow down")), "answered HTTP 429: slow down"),
        (urllib.error.URLError("no route"), "could not be reached"),
    ],
)
def test_a_failed_model_call_raises_a_model_call_error(monkeypatch, error, message):
    def urlopen(request, timeout):
        raise error

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    with pytest.raises(model_call.ModelCallError, match=message):
        model_call.call_model("anthropic", "m", "k", "s", [], 1)
    with pytest.raises(model_call.ModelCallError, match="has no model call"):
        model_call.call_model("google", "m", "k", "s", [], 1)


def test_the_extra_call_is_priced_from_the_server_price_table(tmp_path: Path):
    prices = model_call.load_prices()
    assert model_call.cost_of("claude-sonnet-5-5-20261101", Usage(input_tokens=1_000_000, output_tokens=100_000, cache_read_tokens=10), prices) == pytest.approx(3.000002)
    assert model_call.cost_of("unknown-model", Usage(input_tokens=1), prices) is None
    assert model_call.load_prices(tmp_path / "missing.yaml") == {}
    partial = {"m": {"input": 1.0, "match": ["m"]}, "m-long": {"input": 2.0, "match": ["m-lo"]}}
    assert model_call.price_for("m-longer", partial) == partial["m-long"]
    assert model_call.cost_of("m", Usage(input_tokens=1_000_000), partial) == 1.0
    assert model_call.cost_of("m", Usage(output_tokens=1), partial) is None
