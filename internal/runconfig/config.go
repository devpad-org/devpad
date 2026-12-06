// Package runconfig reads a workspace's run configurations: the commands
// .devpad/run.yml names, which the user starts and stops from the IDE with
// a click, such as a build or a dev server. The file is read from the
// workspace's working tree each time, so an edit shows without a commit.
//
// A run configuration runs in the workspace that has the file, as a command
// typed into its terminal would, with no more power: the file only names
// what the user starts there.
package runconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/devpad-org/devpad/internal/yamlstrict"
)

const (
	// MaxConfigBytes caps the run file.
	MaxConfigBytes = 64 << 10
	// MaxConfigurations caps the configurations in the run file.
	MaxConfigurations = 30
	// maxCWDLength bounds a configuration's working directory.
	maxCWDLength = 1024
)

// Files are where a workspace keeps its run configurations, of which it may
// have one, relative to the workspace's root.
func Files() []string {
	return []string{".devpad/run.yml", ".devpad/run.yaml"}
}

// Config is the run file: its configurations, in the order it lists them.
type Config struct {
	Configurations []Configuration
}

// Configuration is one command the user can start from the IDE.
type Configuration struct {
	// Name is unique within the file.
	Name string `json:"name"`
	// Run is the bash script the configuration runs.
	Run string `json:"run"`
	// CWD is the directory it runs in, relative to the workspace's root;
	// empty for the root itself.
	CWD string `json:"cwd,omitempty"`
	// Port is the port the command serves on, which the IDE offers to open
	// a preview of; 0 when it names none.
	Port int `json:"port,omitempty"`
}

// Find returns the configuration named name.
func (c *Config) Find(name string) (Configuration, bool) {
	for _, configuration := range c.Configurations {
		if configuration.Name == name {
			return configuration, true
		}
	}
	return Configuration{}, false
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// ValidName reports whether name can name a configuration, so that a name
// from a request is checked before anything is looked up by it.
func ValidName(name string) bool {
	return namePattern.MatchString(name)
}

// Parse reads the run file, refusing anything it does not know, so a
// misspelt key fails rather than quietly changing what runs. Its errors say
// what is wrong and on which line, for the user to fix.
func Parse(data []byte) (*Config, error) {
	const empty = "the run file is empty: list your commands under configurations"
	if len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("the run file is %s, over the limit of %s", yamlstrict.SizeOf(len(data)), yamlstrict.SizeOf(MaxConfigBytes))
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New(empty)
		}
		return nil, yamlstrict.SyntaxError(err)
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, yamlstrict.SyntaxError(err)
		}
		return nil, yamlstrict.At(&next, "the run file is one YAML document, but another starts here")
	}
	if len(doc.Content) != 1 {
		return nil, errors.New(empty)
	}

	root := yamlstrict.Deref(doc.Content[0])
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		return nil, errors.New(empty)
	}
	fields, err := yamlstrict.Mapping(root, "the run file")
	if err != nil {
		return nil, err
	}
	var configurations *yaml.Node
	for _, f := range fields {
		if f.Key != "configurations" {
			return nil, yamlstrict.At(f.KeyNode, "unknown key %s: a run file has only configurations", yamlstrict.Quote(f.Key))
		}
		configurations = f.Value
	}
	if configurations == nil {
		return nil, yamlstrict.At(root, "the run file has no configurations: list them under configurations")
	}
	return parseConfigurations(configurations)
}

func parseConfigurations(n *yaml.Node) (*Config, error) {
	const empty = "configurations is empty: give each a name and what it runs"
	if yamlstrict.Deref(n).ShortTag() == "!!null" {
		return nil, yamlstrict.At(n, empty)
	}
	fields, err := yamlstrict.Mapping(n, "configurations")
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, yamlstrict.At(n, empty)
	}
	if len(fields) > MaxConfigurations {
		return nil, yamlstrict.At(fields[MaxConfigurations].KeyNode, "a run file can have at most %d configurations", MaxConfigurations)
	}
	cfg := &Config{Configurations: make([]Configuration, 0, len(fields))}
	for _, f := range fields {
		if !ValidName(f.Key) {
			return nil, yamlstrict.At(f.KeyNode, "%s can't name a configuration: use up to 40 lowercase letters, digits, - and _, starting with a letter or digit", yamlstrict.Quote(f.Key))
		}
		configuration, err := parseConfiguration(f.Key, f.Value)
		if err != nil {
			return nil, err
		}
		cfg.Configurations = append(cfg.Configurations, configuration)
	}
	return cfg, nil
}

func parseConfiguration(name string, n *yaml.Node) (Configuration, error) {
	what := "configuration " + name
	fields, err := yamlstrict.Mapping(n, what)
	if err != nil {
		return Configuration{}, err
	}
	configuration := Configuration{Name: name}
	hasRun := false
	for _, f := range fields {
		v := yamlstrict.Deref(f.Value)
		switch f.Key {
		case "run":
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
				return Configuration{}, yamlstrict.At(f.Value, "%s: run must be the commands it runs, as text", what)
			}
			if strings.TrimSpace(v.Value) == "" {
				return Configuration{}, yamlstrict.At(f.Value, "%s: run is empty", what)
			}
			if strings.ContainsRune(v.Value, 0) {
				return Configuration{}, yamlstrict.At(f.Value, "%s: run contains a NUL character", what)
			}
			configuration.Run, hasRun = v.Value, true
		case "cwd":
			cwd, err := parseCWD(v)
			if err != nil {
				return Configuration{}, yamlstrict.At(f.Value, "%s: %v", what, err)
			}
			configuration.CWD = cwd
		case "port":
			port, err := parsePort(v)
			if err != nil {
				return Configuration{}, yamlstrict.At(f.Value, "%s: %v", what, err)
			}
			configuration.Port = port
		default:
			return Configuration{}, yamlstrict.At(f.KeyNode, "%s: unknown key %s: a configuration has run, cwd and port", what, yamlstrict.Quote(f.Key))
		}
	}
	if !hasRun {
		return Configuration{}, yamlstrict.At(n, "%s has nothing to run: add run with its commands", what)
	}
	return configuration, nil
}

// parseCWD reads a working directory, a path inside the workspace relative
// to its root, which it returns cleaned: "" for the root itself.
func parseCWD(v *yaml.Node) (string, error) {
	const want = "cwd must be a directory in the workspace, relative to its root, such as frontend"
	if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
		return "", errors.New(want)
	}
	raw := strings.TrimSpace(v.Value)
	if raw == "" || len(raw) > maxCWDLength || strings.ContainsRune(raw, 0) || path.IsAbs(raw) {
		return "", errors.New(want)
	}
	cleaned := path.Clean(raw)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", errors.New(want)
	}
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

func parsePort(v *yaml.Node) (int, error) {
	const want = "port must be a port number from 1 to 65535"
	if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" {
		return 0, errors.New(want)
	}
	var port int
	if err := v.Decode(&port); err != nil || port < 1 || port > 65535 {
		return 0, errors.New(want)
	}
	return port, nil
}
