package forge

import (
	"errors"
	"strings"
)

// Remote is the forge host and repository path a git remote URL names.
type Remote struct {
	// Host is lower case, without a port, with known aliases resolved: an
	// upstream at ssh.github.com:443 is on github.com.
	Host string
	// Path is the repository's path on the host, without slashes at either
	// end or a .git suffix, such as org/repo or group/subgroup/project.
	Path string
}

// ErrNotARemote is a URL that names no repository on a host, such as a
// local path, or one devpad can't read a path from.
var ErrNotARemote = errors.New("the upstream URL doesn't name a repository on a forge")

// hostAliases are other names a known forge's git server answers to.
var hostAliases = map[string]string{
	"www.github.com":    "github.com",
	"ssh.github.com":    "github.com",
	"www.gitlab.com":    "gitlab.com",
	"altssh.gitlab.com": "gitlab.com",
}

// ParseRemote reads the host and repository path from a git remote URL in
// any of the forms git takes for a forge: scp-like (git@host:org/repo.git),
// ssh://, git+ssh://, https://, http:// and git://, with or without a user
// and port, and with any number of path segments, as GitLab's subgroups
// have.
func ParseRemote(raw string) (Remote, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\\?#%") {
		return Remote{}, ErrNotARemote
	}

	var authority, path string
	if scheme, rest, ok := strings.Cut(raw, "://"); ok {
		switch strings.ToLower(scheme) {
		case "ssh", "git+ssh", "ssh+git", "https", "http", "git":
		default:
			return Remote{}, ErrNotARemote
		}
		authority, path, ok = strings.Cut(rest, "/")
		if !ok {
			return Remote{}, ErrNotARemote
		}
	} else {
		// scp-like: [user@]host:path. Git reads a colon after a slash as
		// part of a local path, so this is a remote only when the colon
		// comes first.
		colon := strings.Index(raw, ":")
		if colon <= 0 || strings.Contains(raw[:colon], "/") {
			return Remote{}, ErrNotARemote
		}
		authority, path = raw[:colon], raw[colon+1:]
	}

	host := authority
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	if strings.HasPrefix(host, "[") {
		// An IPv6 address is never a forge devpad knows.
		return Remote{}, ErrNotARemote
	}
	host, _, _ = strings.Cut(host, ":")
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return Remote{}, ErrNotARemote
	}
	if alias, ok := hostAliases[host]; ok {
		host = alias
	}

	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimSuffix(path, "/")
	segments := strings.Split(path, "/")
	if len(segments) < 2 {
		return Remote{}, ErrNotARemote
	}
	for _, s := range segments {
		if s == "" || s == "." || s == ".." || strings.HasPrefix(s, "~") {
			return Remote{}, ErrNotARemote
		}
	}
	return Remote{Host: host, Path: path}, nil
}

// SameRepository reports whether two git remote URLs name the same
// repository on the same host, however each is written: over SSH or HTTPS,
// with or without .git, in another case. Two URLs devpad can't read a
// repository from are the same only when they are equal.
func SameRepository(a, b string) bool {
	if a == b {
		return true
	}
	ra, errA := ParseRemote(a)
	rb, errB := ParseRemote(b)
	return errA == nil && errB == nil && ra.Host == rb.Host && strings.EqualFold(ra.Path, rb.Path)
}

// PushURL is the SSH URL devpad pushes to a repository on the upstream's
// forge host with, such as git@github.com:me/widget.git for the path
// me/widget: the form the repo container's SSH configuration and known
// hosts are written for. It fails for an upstream on a host devpad doesn't
// know and for a path that names no repository.
func PushURL(upstreamURL, path string) (string, error) {
	remote, err := ParseRemote(upstreamURL)
	if err != nil {
		return "", err
	}
	if !knownHost(remote.Host) {
		return "", ErrUnknownHost
	}
	if !validPath(path) {
		return "", ErrRepoNotFound
	}
	return "git@" + remote.Host + ":" + path + ".git", nil
}

// OnKnownHost reports whether a git remote URL names a repository on a
// forge host devpad works with (KnownHosts), where pull requests can open.
func OnKnownHost(rawURL string) bool {
	remote, err := ParseRemote(rawURL)
	return err == nil && knownHost(remote.Host)
}

func knownHost(name string) bool {
	for _, h := range KnownHosts() {
		if h.Name == name {
			return true
		}
	}
	return false
}

// WithPath is a git remote URL for the repository at path on the same host
// as rawURL, written as rawURL is: the same scheme, user, host and port,
// and a .git suffix where rawURL has one, so git reaches the one as it
// reaches the other. It fails for a URL that names no repository on a
// forge and for a path that names none.
func WithPath(rawURL, path string) (string, error) {
	remote, err := ParseRemote(rawURL)
	if err != nil {
		return "", err
	}
	if !validPath(path) {
		return "", ErrRepoNotFound
	}
	raw := strings.TrimSpace(rawURL)
	suffix := ""
	if strings.HasSuffix(strings.TrimSuffix(raw, "/"), ".git") {
		suffix = ".git"
	}
	var out string
	if scheme, rest, ok := strings.Cut(raw, "://"); ok {
		authority, _, _ := strings.Cut(rest, "/")
		out = scheme + "://" + authority + "/" + path + suffix
	} else {
		authority, _, _ := strings.Cut(raw, ":")
		out = authority + ":" + path + suffix
	}
	// What git reads from it must be the repository asked for, on the
	// same host, however rawURL was written.
	if moved, err := ParseRemote(out); err != nil || moved.Host != remote.Host || moved.Path != path {
		return "", ErrNotARemote
	}
	return out, nil
}
