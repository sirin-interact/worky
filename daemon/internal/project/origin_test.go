package project

import "testing"

func TestRepositoryName(t *testing.T) {
	for address, want := range map[string]string{
		"https://github.com/Owner/name.git":         "github.com/Owner/name",
		"https://user:secret@GitHub.com/Owner/name": "github.com/Owner/name",
		"git@github.com:Owner/name.git":             "github.com/Owner/name",
		"ssh://git@github.com:22/Owner/name.git/":   "github.com/Owner/name",
		"host:name":            "host/name",
		`C:\src\name`:          "",
		"C:/src/name":          "",
		"/srv/name.git":        "",
		"file:///srv/name.git": "",
		"../name":              "",
		"":                     "",
	} {
		if got := repositoryName(address); got != want {
			t.Errorf("%q: %q, want %q", address, got, want)
		}
	}
}
