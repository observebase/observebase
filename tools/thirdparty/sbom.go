package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const (
	unstated         = "NOASSERTION"
	sameForSameInput = "1970-01-01T00:00:00Z"
	documentID       = "SPDXRef-DOCUMENT"
)

type spdxDocument struct {
	Version       string             `json:"spdxVersion"`
	DataLicense   string             `json:"dataLicense"`
	ID            string             `json:"SPDXID"`
	Name          string             `json:"name"`
	Namespace     string             `json:"documentNamespace"`
	Creation      spdxCreation       `json:"creationInfo"`
	Packages      []spdxPackage      `json:"packages"`
	Relationships []spdxRelationship `json:"relationships"`
}

type spdxCreation struct {
	Creators []string `json:"creators"`
	Created  string   `json:"created"`
}

type spdxPackage struct {
	ID               string         `json:"SPDXID"`
	Name             string         `json:"name"`
	Version          string         `json:"versionInfo,omitempty"`
	DownloadLocation string         `json:"downloadLocation"`
	FilesAnalyzed    bool           `json:"filesAnalyzed"`
	LicenseConcluded string         `json:"licenseConcluded"`
	LicenseDeclared  string         `json:"licenseDeclared"`
	LicenseComments  string         `json:"licenseComments,omitempty"`
	Copyright        string         `json:"copyrightText"`
	References       []spdxLocation `json:"externalRefs,omitempty"`
}

type spdxLocation struct {
	Category string `json:"referenceCategory"`
	Type     string `json:"referenceType"`
	Locator  string `json:"referenceLocator"`
}

type spdxRelationship struct {
	From string `json:"spdxElementId"`
	Type string `json:"relationshipType"`
	To   string `json:"relatedSpdxElement"`
}

func npmLocator(name, version string) string {
	return "pkg:npm/" + strings.Replace(name, "@", "%40", 1) + "@" + url.QueryEscape(version)
}

func renderSBOM(pkgs []pkg) ([]byte, error) {
	doc := spdxDocument{
		Version: "SPDX-2.3", DataLicense: "CC0-1.0", ID: documentID, Name: "JavaScript packages in Observebase",
		Creation: spdxCreation{Creators: []string{"Organization: Observebase"}, Created: sameForSameInput},
	}
	content := sha256.New()
	for i, p := range pkgs {
		id := fmt.Sprintf("SPDXRef-Package-%d", i+1)
		entry := spdxPackage{
			ID: id, Name: p.name, Version: p.version, DownloadLocation: unstated,
			LicenseConcluded: unstated, LicenseDeclared: p.license, Copyright: unstated,
		}
		if !allowed(p.license) {
			entry.LicenseDeclared, entry.LicenseComments = unstated, p.license
		}
		if p.locator != "" {
			entry.References = []spdxLocation{{Category: "PACKAGE-MANAGER", Type: "purl", Locator: p.locator}}
		}
		doc.Packages = append(doc.Packages, entry)
		doc.Relationships = append(doc.Relationships, spdxRelationship{From: documentID, Type: "DESCRIBES", To: id})
		_, _ = fmt.Fprintln(content, p.name, p.version, p.license, p.locator)
	}
	doc.Namespace = fmt.Sprintf("https://observebase.com/spdx/javascript-packages-%x", content.Sum(nil))
	body, err := json.MarshalIndent(doc, "", " ")
	return append(body, '\n'), err
}
