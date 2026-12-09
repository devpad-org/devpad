package runconfig

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseReadsConfigurationsInOrder(t *testing.T) {
	cfg, err := Parse([]byte(`# .devpad/run.yml
configurations:
  dev:
    run: npm run dev
    cwd: frontend/
    port: 5173
  build:
    run: |
      make build
      echo done
  root:
    run: ls
    cwd: .
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Configuration{
		{Name: "dev", Run: "npm run dev", CWD: "frontend", Port: 5173},
		{Name: "build", Run: "make build\necho done\n"},
		{Name: "root", Run: "ls"},
	}
	if !reflect.DeepEqual(cfg.Configurations, want) {
		t.Fatalf("got %+v\nwant %+v", cfg.Configurations, want)
	}
	if got, ok := cfg.Find("build"); !ok || got.Name != "build" {
		t.Fatalf("Find(build) = %+v, %v", got, ok)
	}
	if _, ok := cfg.Find("nope"); ok {
		t.Fatal("Find found a configuration the file doesn't have")
	}
}

func TestParseRefusesWhatItDoesNotKnow(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"empty":           {"", "the run file is empty"},
		"null":            {"~", "the run file is empty"},
		"two documents":   {"configurations:\n  a:\n    run: x\n---\nb: 1\n", "line 4: the run file is one YAML document"},
		"syntax":          {"configurations: [\n", "did not find expected node content"},
		"unknown top key": {"jobs:\n  a:\n    run: x\n", `line 1: unknown key "jobs"`},
		"no configs":      {"configurations:\n", "line 1: configurations is empty"},
		"empty configs":   {"configurations: {}\n", "configurations is empty"},
		"list":            {"configurations:\n  - run: x\n", "configurations must be a mapping"},
		"bad name":        {"configurations:\n  Dev Server:\n    run: x\n", `line 2: "Dev Server" can't name a configuration`},
		"no run":          {"configurations:\n  a:\n    cwd: x\n", "line 3: configuration a has nothing to run"},
		"empty run":       {"configurations:\n  a:\n    run: '  '\n", "line 3: configuration a: run is empty"},
		"run not text":    {"configurations:\n  a:\n    run: [x]\n", "run must be the commands it runs"},
		"run number":      {"configurations:\n  a:\n    run: 1\n", "run must be the commands it runs"},
		"unknown key":     {"configurations:\n  a:\n    run: x\n    timeout: 1m\n", `line 4: configuration a: unknown key "timeout"`},
		"absolute cwd":    {"configurations:\n  a:\n    run: x\n    cwd: /etc\n", "cwd must be a directory in the workspace"},
		"escaping cwd":    {"configurations:\n  a:\n    run: x\n    cwd: a/../../b\n", "cwd must be a directory in the workspace"},
		"parent cwd":      {"configurations:\n  a:\n    run: x\n    cwd: ..\n", "cwd must be a directory in the workspace"},
		"empty cwd":       {"configurations:\n  a:\n    run: x\n    cwd: ''\n", "cwd must be a directory in the workspace"},
		"port text":       {"configurations:\n  a:\n    run: x\n    port: '80'\n", "port must be a port number"},
		"port zero":       {"configurations:\n  a:\n    run: x\n    port: 0\n", "port must be a port number"},
		"port too big":    {"configurations:\n  a:\n    run: x\n    port: 70000\n", "port must be a port number"},
		"twice":           {"configurations:\n  a:\n    run: x\n  a:\n    run: y\n", `configurations has "a" twice`},
		"merge key":       {"base: &b\n  run: x\nconfigurations:\n  a:\n    <<: *b\n", "unknown key"},
		"merge in config": {"configurations:\n  a:\n    <<: {run: x}\n", "merge keys (<<) aren't supported"},
	} {
		_, err := Parse([]byte(tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one containing %q", name, err, tc.want)
		}
	}
}

func TestParseBoundsTheFile(t *testing.T) {
	if _, err := Parse(make([]byte, MaxConfigBytes+1)); err == nil || !strings.Contains(err.Error(), "over the limit of 64 KB") {
		t.Fatalf("an oversized file: %v", err)
	}
	var b strings.Builder
	b.WriteString("configurations:\n")
	for i := 0; i <= MaxConfigurations; i++ {
		fmt.Fprintf(&b, "  c%d:\n    run: x\n", i)
	}
	if _, err := Parse([]byte(b.String())); err == nil || !strings.Contains(err.Error(), "at most 30 configurations") {
		t.Fatalf("too many configurations: %v", err)
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"dev": true, "dev-server": true, "a_1": true, "2024": true,
		"": false, "Dev": false, "-dev": false, "dev server": false, "../x": false,
		strings.Repeat("a", 40): true, strings.Repeat("a", 41): false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
}
