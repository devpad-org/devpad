package forge

import (
	"errors"
	"testing"
)

func TestParseRemote(t *testing.T) {
	tests := []struct {
		url  string
		want Remote
	}{
		{"git@github.com:org/repo.git", Remote{"github.com", "org/repo"}},
		{"git@github.com:org/repo", Remote{"github.com", "org/repo"}},
		{"github.com:org/repo.git", Remote{"github.com", "org/repo"}},
		{"  git@GitHub.com:Org/Repo.git\n", Remote{"github.com", "Org/Repo"}},
		{"ssh://git@github.com/org/repo.git", Remote{"github.com", "org/repo"}},
		{"ssh://git@ssh.github.com:443/org/repo.git", Remote{"github.com", "org/repo"}},
		{"git+ssh://git@github.com/org/repo.git", Remote{"github.com", "org/repo"}},
		{"https://github.com/org/repo.git", Remote{"github.com", "org/repo"}},
		{"https://github.com/org/repo/", Remote{"github.com", "org/repo"}},
		{"https://www.github.com/org/repo", Remote{"github.com", "org/repo"}},
		{"http://github.com:80/org/repo", Remote{"github.com", "org/repo"}},
		{"git://github.com/org/repo.git", Remote{"github.com", "org/repo"}},
		{"git@gitlab.com:group/sub/deeper/project.git", Remote{"gitlab.com", "group/sub/deeper/project"}},
		{"ssh://git@altssh.gitlab.com:443/group/project.git", Remote{"gitlab.com", "group/project"}},
		{"https://gitlab.com/group/sub/project.git", Remote{"gitlab.com", "group/sub/project"}},
		{"git@git.example.com:team/app.git", Remote{"git.example.com", "team/app"}},
		{"ssh://git@git.example.com:2222/team/app.git", Remote{"git.example.com", "team/app"}},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			got, err := ParseRemote(tt.url)
			if err != nil {
				t.Fatalf("ParseRemote: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseRemoteRefusesWhatIsNoForgeRepo(t *testing.T) {
	for _, url := range []string{
		"",
		"/srv/git/repo.git",
		"./repo",
		"file:///srv/git/repo.git",
		"ftp://github.com/org/repo",
		"https://github.com",
		"https://github.com/org",
		"git@github.com:repo.git",
		"git@github.com:",
		"https://github.com/org/../repo",
		"https://github.com/org//repo",
		"https://github.com/org/repo?tab=readme",
		"https://github.com/org/repo#readme",
		"https://github.com/org/re%2Fpo",
		"git@github.com:~user/repo.git",
		"ssh://git@[::1]:22/org/repo.git",
		"dir/with:colon/repo",
		"git@github.com:org/repo name",
	} {
		t.Run(url, func(t *testing.T) {
			if got, err := ParseRemote(url); !errors.Is(err, ErrNotARemote) {
				t.Fatalf("ParseRemote(%q) = %+v, %v; want ErrNotARemote", url, got, err)
			}
		})
	}
}

func TestOnKnownHost(t *testing.T) {
	for url, want := range map[string]bool{
		"git@github.com:acme/widget.git":     true,
		"https://gitlab.com/group/sub/thing": true,
		"ssh://git@ssh.github.com:443/a/b":   true,
		"git@git.example.com:acme/widget":    false,
		"/srv/git/widget.git":                false,
		"":                                   false,
	} {
		if got := OnKnownHost(url); got != want {
			t.Errorf("%q: got %v", url, got)
		}
	}
}

// WithPath writes another repository's URL the way the one it's given is
// written, so git reaches both alike.
func TestWithPath(t *testing.T) {
	for _, c := range []struct{ url, path, want string }{
		{"git@github.com:me/widget.git", "acme/widget", "git@github.com:acme/widget.git"},
		{"https://github.com/me/widget", "acme/widget", "https://github.com/acme/widget"},
		{"ssh://git@ssh.github.com:443/me/widget.git", "acme/widget", "ssh://git@ssh.github.com:443/acme/widget.git"},
		{"https://gitlab.com/me/widget.git/", "group/sub/widget", "https://gitlab.com/group/sub/widget.git"},
	} {
		got, err := WithPath(c.url, c.path)
		if err != nil || got != c.want {
			t.Errorf("%q with %q: got %q, %v", c.url, c.path, got, err)
		}
	}
	for _, c := range []struct{ url, path string }{
		{"/srv/git/widget.git", "acme/widget"},
		{"git@github.com:me/widget.git", "widget"},
		{"git@github.com:me/widget.git", "acme/../widget"},
	} {
		if got, err := WithPath(c.url, c.path); err == nil {
			t.Errorf("%q with %q: got %q", c.url, c.path, got)
		}
	}
}
