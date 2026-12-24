The option conformance test checks that every catalogued Grafana option, set to a non-default value, converts.
`TestOptionConformance` and `TestConformanceCatalogs` in `pkg/grafana/conformance_test.go` read this directory.

## Licence

Grafana is AGPL-3.0.
A catalog holds Grafana option names (JSON keys) and option values (enum members, numbers, booleans, short strings) only.
It holds no Grafana description, comment, type definition or code.
Each catalog names the Grafana v12.3.0 files it was read from under `sources`.
Every `base.json` is authored in this repository under Apache-2.0.

## Layout

One directory per area.
An area name is lowercase `[a-z0-9-]+`, such as `dashboard`, `timeseries`, `fieldconfig` or `transformations`.

| File | Content |
| --- | --- |
| `base.json` | A minimal Grafana dashboard that imports fully. |
| `catalog.json` | The area's options with non-default values. |
| `seed.txt` | Frozen history: the ids that failed when the area was first catalogued, sorted, one per line. No test reads it and it is never edited. |

## Catalog

`catalog.json` has `grafana` (always `v12.3.0`), `sources` (not empty), `root` and `entries`.
Unknown fields are refused.

`root` is the path inside `base.json` that every entry `path` and `with` key is relative to.
It is `""` for the dashboard, `panels[0]` for a panel, `panels[0].targets[0]` for a query, `templating.list[0]` for a variable and `panels[0].transformations[0]` for a transformation.

An entry has `id`, `path`, `value`, and optionally `with` and `expect`.

- `id` matches `^[A-Za-z0-9_.\[\]=:+-]{1,200}$` and is unique in the catalog.
  By convention it is `<path>=<value label>`, the label being the value or a short tag for objects and lists.
- `path` uses the importer's report syntax: keys joined by `.`, array indexes as `[n]`.
  Setting a path creates missing objects.
  An index may address an existing element or the next one, which appends.
  Any other index, a path through a scalar, and a key that contains `.` or `[` are catalog errors.
- `value` is the non-default value to set.
  Every enum member except the default gets its own entry, booleans get the negation of the default, numbers and strings get one representative value, and lists and objects get one representative value per distinct behaviour.
- `with` holds prerequisite settings, applied before `path` in key order.
  The entry's baseline is `base.json` plus `with`, without `path`.
  A `with` key equal to `path` is a catalog error.
- `expect` is one of the following.

| `expect` | The variant must |
| --- | --- |
| `convert` (default) | Import cleanly, and its Spec must differ from the baseline's. |
| `convert_noted` | Convert as `convert` does (the Spec must differ from the baseline's), and the report must carry an issue at the option's path and no issue elsewhere. The issue must not be an exclusion decision. For an option that imports what it can and tells the user what it left out. |
| `cosmetic` | Import cleanly with the baseline's Spec, and `isCosmetic(path, value)` must be true. Only for areas whose root is a panel, so a cosmetic option needs both a `cosmeticOptions` entry and a catalog line. |
| `bookkeeping` | Import cleanly with the baseline's Spec. For ids, versions, editor and transport state, inputs Grafana rejects, and options Grafana itself does not draw in this context (for example an axis option on a panel without a value axis); never for an option that changes what a Grafana user sees. |
| `excluded` | Not import cleanly. For a feature left out of Observebase on purpose (alert rules, annotations, Grafana's HTTP API and Live, export, and the options listed as not imported on the [import page of the docs](https://docs.observebase.com/use/import-grafana/)); never a gap. The import report gives such an option the reason of one of the decisions in `pkg/grafana/exclusions.go`; `TestExcludedEntriesCarryADecision` checks every `excluded` entry, and a new exclusion needs a decision and an `excludedOptions` row. |

A `convert_noted` entry is the one outcome that imports with report lines: a panel line that is not `imported` or a note, all at the option's path or on its parents or children, none carrying the reason of a decision in `pkg/grafana/exclusions.go`.

Importing cleanly means `Convert` returns no error, the result is ready (every source datasource has a match), every panel line is `imported` and the report has no notes.

For an area whose root is a panel, a `convert` or `convert_noted` entry whose value is the importer's own Grafana default is a catalog error.

## No known gaps

Every entry has an outcome.
An entry that does not pass fails `TestOptionConformance` with the outcome.
A file in an area's `gaps/` directory fails `TestOptionConformance` and `TestConformanceCatalogs`: every option needs a conformance outcome now that M2 is closed.
To keep an option out of the conversion, give its entry `bookkeeping`, `cosmetic`, `convert_noted` or `excluded` with the decision that explains it.

## Adding an area

1. Write `base.json` and `catalog.json`.
2. Run `go test ./pkg/grafana -run TestConformanceCatalogs -count=1` until the catalog is well formed and the base imports cleanly.
3. Run `go test ./pkg/grafana -run TestOptionConformance -count=1` until every entry passes.
4. Commit the area.

`go test ./pkg/grafana -run 'TestOptionConformance|TestConformanceCatalogs' -count=1 -v` logs one line per area, `<area>: <n> entries, <p> pass`, and a total.

## Option map

`TestOptionMapIsCurrent` records, for every passing `convert` and `convert_noted` entry, the Spec fields that differ between the baseline's Spec and the variant's, keyed by option scope and option path, in `pkg/grafana/optionmap.json`.
The importer reads that file to name the Spec field an option became.
The file is generated and never edited by hand: the test fails when it differs from a fresh run, and `make golden` rewrites it.

## Corpus guard

`TestCorpusOptionsAreCatalogued` requires every option of every corpus dashboard to resolve to a catalog entry of its scope.
An option is covered when a catalog entry sits at its path (indexes as `[]`, and keys that name user data, such as a series name in `aliasColors` or a renamed field, as `*`).
It is also covered when an entry above it holds the rest of the path in its value, and every object on the way down that the dashboard discriminates by `id` or `type` has the same discriminator in the entry's value, or when an entry above it is `excluded` or `bookkeeping`, which covers its whole subtree.
A panel's own `type`, a variable's `type`, a transformation's `id`, the dashboard's export keys (`__inputs`, `__requires`, `__elements`) and the copies Grafana saved of repeated panels are not options.
The entries of the `panel` and `fieldconfig` areas are generic to every panel type, and a datasource reference's `type` never counts as a discriminator.

A new corpus file therefore comes with the catalog entries of the options it uses, and the test fails with `<scope>: <option> is not catalogued; add a catalog entry` for any option that has none.

Legacy and plugin panels are scoped by the Grafana type they are written with (`panel:graph`, `panel:singlestat`, `panel:natel-discrete-panel`), so their vocabulary never mixes with the modern panel's.
An area for one of them uses a base panel of that type.
