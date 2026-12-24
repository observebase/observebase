package main

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	mitText = "Permission is hereby granted, free of charge, to any person obtaining a copy\nof this software"
	gplText = "GNU GENERAL PUBLIC LICENSE\nVersion 3"
	bsdText = "Redistributions of source code must retain the above copyright notice"
)

func smallTree() map[string]string {
	return map[string]string{
		"go.mod": "module github.com/observebase/observebase\n\ngo 1.27\n\nrequire example.com/dep v1.2.3\n\n" +
			"require example.com/unlinked v1.0.0\n\nreplace example.com/dep => ./deps/dep\n\nreplace example.com/unlinked => ./deps/unlinked\n",
		"cmd/observebase-server/main.go": "package main\n\nimport _ \"example.com/dep/nested\"\n\nfunc main() {}\n",
		"cmd/observebase/main.go":        "package main\n\nfunc main() {}\n",
		"deps/dep/go.mod":                "module example.com/dep\n",
		"deps/dep/LICENSE":               mitText,
		"deps/dep/NOTICE":                "The dep notice",
		"deps/dep/license.go":            "package dep\n",
		"deps/dep/nested/nested.go":      "package nested\n",
		"deps/dep/nested/LICENSE":        bsdText,
		"deps/dep/other/LICENSE":         gplText,
		"deps/unlinked/go.mod":           "module example.com/unlinked\n",

		"web/package.json":                                         `{"dependencies": {"a": "1.0.0", "font": "5.0.0"}, "devDependencies": {"styles": "3.0.0", "tester": "1.0.0"}}`,
		"web/src/index.css":                                        "@import \"styles\";\n@import \"./own.css\";\n",
		"web/src/atlas/LICENSE.atlas":                              mitText,
		"web/node_modules/a/package.json":                          `{"name": "a", "version": "1.0.0", "license": "MIT", "dependencies": {"b": "2"}, "optionalDependencies": {"absent": "1", "b": "2"}}`,
		"web/node_modules/a/LICENSE.md":                            "The license of a",
		"web/node_modules/a/node_modules/b/LICENCE":                "The license of the nested b",
		"web/node_modules/a/node_modules/b/package.json":           `{"name": "b", "version": "2.0.0", "license": "(GPL-3.0 OR ISC)"}`,
		"web/node_modules/b/package.json":                          `{"name": "b", "version": "1.0.0", "license": "GPL-3.0"}`,
		"web/node_modules/font/package.json":                       `{"name": "font", "version": "5.0.0", "license": "OFL-1.1"}`,
		"web/node_modules/font/LICENSE":                            "The font license",
		"web/node_modules/styles/package.json":                     `{"name": "styles", "version": "3.0.0", "license": "MIT"}`,
		"web/node_modules/styles/LICENSE":                          "The license of styles",
		"web/node_modules/tester/package.json":                     `{"name": "tester", "version": "1.0.0", "license": "GPL-3.0"}`,
		"web/node_modules/vite/package.json":                       `{"name": "vite", "version": "8.0.0", "license": "MIT"}`,
		"web/node_modules/vite/LICENSE.md":                         "The license of vite",
		"web/node_modules/rolldown/package.json":                   `{"name": "rolldown", "version": "1.0.0", "license": "MIT"}`,
		"web/node_modules/rolldown/LICENSE":                        "The license of rolldown",
		"harness/package.json":                                     `{"packageManager": "bun@1.4.2", "dependencies": {"@ai-sdk/provider-utils": "5", "@ai-sdk/provider": "4"}}`,
		"harness/node_modules/@ai-sdk/provider-utils/package.json": `{"name": "@ai-sdk/provider-utils", "version": "5.0.0", "license": "Apache-2.0"}`,
		"harness/node_modules/@ai-sdk/provider/package.json":       `{"name": "@ai-sdk/provider", "version": "4.0.0", "license": "Apache-2.0"}`,
		"harness/node_modules/@ai-sdk/provider/LICENSE":            "The provider license",
		"tools/thirdparty/texts/bun-1.4.2/LICENSE.md":              "The license of Bun",
	}
}

func generate(t *testing.T, change map[string]string) (licenses, javascript string, err error) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	files := smallTree()
	maps.Copy(files, change)
	for name, body := range files {
		if body == "" {
			continue
		}
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(root, "bin")
	if err := run(root, out); err != nil {
		if _, statErr := os.Stat(out); statErr == nil {
			t.Error("a refused run still wrote its files")
		}
		return "", "", err
	}
	texts, textsErr := readFile(filepath.Join(out, licensesFile))
	packages, packagesErr := readFile(filepath.Join(out, javascriptFile))
	if err := errors.Join(textsErr, packagesErr); err != nil {
		t.Fatal(err)
	}
	return string(texts), string(packages), nil
}

func TestTheSBOMNamesEveryJavaScriptPackageOfTheLicenseTextsAndNoGoModule(t *testing.T) {
	licenses, javascript, err := generate(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	var doc spdxDocument
	if err := json.Unmarshal([]byte(javascript), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for i, p := range doc.Packages {
		if !strings.Contains(licenses, "\n"+p.Name+" "+p.Version+"\nLicense: ") {
			t.Errorf("the license texts lack %s %s", p.Name, p.Version)
		}
		if doc.Relationships[i].To != p.ID {
			t.Errorf("the document does not describe %s", p.ID)
		}
		got[p.Name] = p.LicenseDeclared
		if len(p.References) > 0 {
			got[p.Name] += " " + p.References[0].Locator
		}
	}
	want := map[string]string{
		"@ai-sdk/provider":       "Apache-2.0 pkg:npm/%40ai-sdk/provider@4.0.0",
		"@ai-sdk/provider-utils": "Apache-2.0 pkg:npm/%40ai-sdk/provider-utils@5.0.0",
		"Bun":                    "NOASSERTION pkg:github/oven-sh/bun@bun-v1.4.2",
		"Copied into web/src/atlas/LICENSE.atlas": "MIT",
		"a":        "MIT pkg:npm/a@1.0.0",
		"b":        "(GPL-3.0 OR ISC) pkg:npm/b@2.0.0",
		"font":     "OFL-1.1 pkg:npm/font@5.0.0",
		"rolldown": "MIT pkg:npm/rolldown@1.0.0",
		"styles":   "MIT pkg:npm/styles@3.0.0",
		"vite":     "MIT pkg:npm/vite@8.0.0",
	}
	if !maps.Equal(got, want) {
		t.Errorf("packages = %v, want %v", got, want)
	}
	if again, err := renderSBOM(nil); err != nil || strings.Contains(string(again), doc.Namespace) {
		t.Errorf("another list has the same namespace %s, %v", doc.Namespace, err)
	}
}

func TestTheFileHoldsWhatShipsAndNothingElse(t *testing.T) {
	got, _, err := generate(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nexample.com/dep v1.2.3\nLicense: BSD-2-Clause AND MIT\n", "--- NOTICE\n\nThe dep notice", "--- nested/LICENSE\n\n" + bsdText,
		"\nGo standard library 1.", "\na 1.0.0\nLicense: MIT\n", "The license of a", "\nb 2.0.0\nLicense: (GPL-3.0 OR ISC)\n",
		"The license of the nested b", "\nfont 5.0.0\nLicense: OFL-1.1\n", "The font license", "The license of styles",
		"The license of vite", "The license of rolldown", "\n@ai-sdk/provider-utils 5.0.0\nLicense: Apache-2.0\n", "--- provider/LICENSE\n\nThe provider license",
		"\nCopied into web/src/atlas/LICENSE.atlas", "\nBun 1.4.2\n", "The license of Bun",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the file lacks %q", want)
		}
	}
	for _, unwanted := range []string{"example.com/unlinked", gplText, "tester", "b 1.0.0"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the file has %q, which does not ship", unwanted)
		}
	}
}

func TestAMissingTextOrARefusedLicenseFails(t *testing.T) {
	for name, c := range map[string]struct {
		change map[string]string
		want   string
	}{
		"an npm package without a text": {map[string]string{"web/node_modules/a/LICENSE.md": ""}, "a 1.0.0 has no license text"},
		"an npm package with only a notice": {
			map[string]string{"web/node_modules/a/LICENSE.md": "", "web/node_modules/a/NOTICE": "A notice"}, "a 1.0.0 has no license text",
		},
		"an npm package with a refused license": {
			map[string]string{"web/node_modules/font/package.json": `{"name": "font", "version": "5.0.0", "license": "GPL-3.0"}`},
			`font 5.0.0 has the license "GPL-3.0", which is not on the allowed list`,
		},
		"an npm package that names no license": {
			map[string]string{"web/node_modules/font/package.json": `{"name": "font", "version": "5.0.0"}`}, `font 5.0.0 has the license ""`,
		},
		"an npm package that is not installed": {map[string]string{"web/node_modules/font/package.json": ""}, "font is not installed"},
		"a Go module without a text":           {map[string]string{"deps/dep/LICENSE": "", "deps/dep/nested/LICENSE": ""}, "example.com/dep v1.2.3 has no license text"},
		"a Go module with a refused license":   {map[string]string{"deps/dep/LICENSE": gplText}, `example.com/dep v1.2.3 has the license "BSD-2-Clause AND gnu general public license"`},
		"a Go module with an unknown license":  {map[string]string{"deps/dep/LICENSE": "All rights reserved"}, `has the license "BSD-2-Clause AND unrecognized"`},
		"a copied source with an unknown text": {map[string]string{"web/src/atlas/LICENSE.atlas": "All rights reserved"}, "Copied into web/src/atlas/LICENSE.atlas"},
		"a new Bun version": {
			map[string]string{"harness/package.json": `{"packageManager": "bun@1.5.0"}`}, "the Bun runtime 1.5.0, which is compiled into observebase-harness, has no license text",
		},
		"a harness that names no Bun version": {map[string]string{"harness/package.json": `{}`}, "names no Bun version"},
		"a Go command that does not build":    {map[string]string{"cmd/observebase/main.go": "package main\n\nimport _ \"example.com/nowhere\"\n"}, "example.com/nowhere"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := generate(t, c.change); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to say %q", err, c.want)
			}
		})
	}
}

func TestAnExpressionIsAllowedWhenOneWholeChoiceIs(t *testing.T) {
	for license, want := range map[string]bool{
		"MIT": true, "(AFL-2.1 OR BSD-3-Clause)": true, "Apache-2.0 AND MIT": true,
		"MIT AND GPL-3.0": false, "GPL-3.0 OR LGPL-2.1": false, "": false, "SEE LICENSE IN EULA": false,
	} {
		if got := allowed(license); got != want {
			t.Errorf("allowed(%q) = %v, want %v", license, got, want)
		}
	}
}

func TestATextIsRecognizedByItsWords(t *testing.T) {
	for want, body := range map[string]string{
		"MIT":                               mitText,
		"ISC":                               "Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee",
		"Apache-2.0":                        "Apache License\n   Version 2.0, January 2004",
		"BSD-2-Clause":                      bsdText,
		"BSD-3-Clause":                      bsdText + "\nNeither the name of the author",
		"gnu affero general public license": "GNU AFFERO GENERAL PUBLIC LICENSE",
		unrecognized:                        "Ask us first",
	} {
		if got := licensesOf([]text{{file: "LICENSE", body: body}}); got != want {
			t.Errorf("licensesOf(%q) = %q, want %q", body, got, want)
		}
	}
}
