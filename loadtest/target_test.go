package main

import "testing"

func TestTheTargetRefusesTheDemoStackALocalServerAndUnnamedRemoteHosts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		target, remote, want string
	}{
		{"http://localhost:48080", "", ""},
		{"https://127.0.0.1:48080/", "", ""},
		{"http://[::1]:9000", "", ""},
		{"http://LOCALHOST:8080", "", "8080 is the demo stack or a local server, not the replicas stack; run make replicas-up and target http://localhost:48080"},
		{"http://127.0.0.2:8080", "", "8080 is the demo stack or a local server, not the replicas stack; run make replicas-up and target http://localhost:48080"},
		{"https://load.example.com", "", "load.example.com is not this computer; pass --remote load.example.com to load test it on purpose"},
		{"https://load.example.com", "other.example.com", "load.example.com is not this computer; pass --remote load.example.com to load test it on purpose"},
		{"https://load.example.com:8080", "LOAD.example.com", ""},
		{"ftp://localhost:48080", "", `"ftp://localhost:48080" must start with http:// or https://`},
		{"http://", "", `"http://" names no host`},
		{"http://bad host", "", `"http://bad host" is not a URL`},
	}
	for _, c := range cases {
		u, err := checkTarget(c.target, c.remote)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want || (err == nil) != (u != nil) {
			t.Errorf("checkTarget(%q, %q) = %v, %q, want %q", c.target, c.remote, u, got, c.want)
		}
	}
}
