package project

import (
	"net/url"
	"strings"
)

// Origin returns the address of the repository that the one at path was cloned
// from, such as github.com/owner/name: the same for everyone, however they
// reach it, and without what they sign in with. It is "" when there is none,
// or when it is only a directory.
func Origin(path string) string {
	out, err := git(queryLimit, path, "remote", "get-url", "--", "origin")
	if err != nil {
		return ""
	}
	return repositoryName(strings.TrimSpace(out))
}

func repositoryName(address string) string {
	var host, path string
	if strings.Contains(address, "://") {
		u, err := url.Parse(address)
		if err != nil || u.Scheme == "file" {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else {
		// As in git@github.com:owner/name.git, and not a drive of Windows.
		before, after, ok := strings.Cut(address, ":")
		if !ok || len(before) < 2 || strings.ContainsAny(before, `/\`) {
			return ""
		}
		_, host, ok = strings.Cut(before, "@")
		if !ok {
			host = before
		}
		path = after
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return ""
	}
	return strings.ToLower(host) + "/" + path
}

// UserName returns the name git puts on commits at path, or everywhere when
// path is "", or "".
func UserName(path string) string {
	args := []string{"config", "--get", "user.name"}
	if path == "" {
		args = []string{"config", "--global", "--get", "user.name"}
	}
	out, err := git(queryLimit, path, args...)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
