package assets

import "testing"

func TestEachImageTypeIsCheckedByItsSignature(t *testing.T) {
	t.Parallel()
	avif := []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00")
	cases := []struct {
		name, mediaType string
		body            []byte
		want            bool
	}{
		{"png", "image/png", pngBytes, true},
		{"png as jpeg", "image/jpeg", pngBytes, false},
		{"jpeg", "image/jpeg", []byte{0xff, 0xd8, 0xff, 0xe0}, true},
		{"gif87", "image/gif", []byte("GIF87a.."), true},
		{"gif89", "image/gif", []byte("GIF89a.."), true},
		{"gif other", "image/gif", []byte("GIF90a.."), false},
		{"webp", "image/webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), true},
		{"webp short", "image/webp", []byte("RIFF"), false},
		{"avif", "image/avif", avif, true},
		{"avis", "image/avif", []byte("\x00\x00\x00\x1cftypavis\x00\x00\x00\x00"), true},
		{"heic", "image/avif", []byte("\x00\x00\x00\x1cftypheic\x00\x00\x00\x00"), false},
		{"avif short", "image/avif", avif[:8], false},
		{"svg", "image/svg+xml", []byte(`<?xml version="1.0"?><!-- c --><svg xmlns="http://www.w3.org/2000/svg"/>`), true},
		{"html as svg", "image/svg+xml", []byte(`<html><svg/></html>`), false},
		{"not xml", "image/svg+xml", []byte(`plain`), false},
		{"unknown type", "image/bmp", []byte("BM"), false},
	}
	for _, c := range cases {
		if got := sniffImage(c.body, c.mediaType); got != c.want {
			t.Errorf("%s: sniffImage = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOnlyOneGeoJSONObjectOfAKnownTypeIsValid(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		`{"type":"FeatureCollection","features":[]}`: true,
		`{"type":"Feature"} `:                        true,
		`{"type":"Feature"}{"type":"Feature"}`:       false,
		`{"type":"Topology"}`:                        false,
		`[{"type":"Point"}]`:                         false,
		`{"type":1}`:                                 false,
		`not json`:                                   false,
	}
	for body, want := range cases {
		if _, got := validGeoJSON([]byte(body)); got != want {
			t.Errorf("validGeoJSON(%s) = %v, want %v", body, got, want)
		}
	}
}
