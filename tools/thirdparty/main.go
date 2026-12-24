package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const header = `Third-party software in Observebase

These are the third-party packages in the Observebase server, web app, agent process and command line client, with their license texts.
One file covers every edition and platform, so a download can hold fewer packages than are listed here.
NOTICE credits what was copied into the source tree.
`

const (
	licensesFile   = "THIRD_PARTY_LICENSES.txt"
	javascriptFile = "javascript-packages.spdx.json"
)

func main() {
	root := flag.String("root", ".", "the repository to read")
	out := flag.String("out", "bin", "the folder to write "+licensesFile+" and "+javascriptFile+" to")
	flag.Parse()
	if err := run(*root, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root, out string) error {
	all, javascript, err := shipped(root)
	if err != nil {
		return err
	}
	sbom, err := renderSBOM(javascript)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o750); err != nil {
		return err
	}
	if err := errors.Join(write(filepath.Join(out, licensesFile), render(all)), write(filepath.Join(out, javascriptFile), sbom)); err != nil {
		return err
	}
	fmt.Printf("%s: %d packages in %s, %d of them in %s\n", out, len(all), licensesFile, len(javascript), javascriptFile)
	return nil
}

func write(path string, body []byte) error {
	file, err := os.Create(path) //nolint:gosec // Whoever runs the tool chooses the folder.
	if err != nil {
		return err
	}
	_, err = file.Write(body)
	return errors.Join(err, file.Close())
}
