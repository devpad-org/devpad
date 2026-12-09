package pipeline

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/devpad-org/devpad/internal/yamlstrict"
)

// A pipeline file names its jobs, each a bash script with an optional
// timeout and the project services it gets fresh copies of. Parse refuses
// anything it doesn't know, saying on which line, so a typo never quietly
// skips a job.

const (
	// MaxConfigBytes caps a pipeline's YAML.
	MaxConfigBytes = 64 << 10
	// MaxJobs caps the jobs in a pipeline.
	MaxJobs = 20
	// DefaultTimeout is how long a job may run when it does not say.
	DefaultTimeout = 10 * time.Minute
	// MinTimeout is the shortest a job may ask to run.
	MinTimeout = time.Second
	// MaxTimeout is the longest a job may ask to run.
	MaxTimeout = time.Hour
	// maxJobServices caps the services one job asks for.
	maxJobServices = 8
)

// Config is a pipeline: its jobs, in the order the file lists them.
type Config struct {
	Jobs []Job
}

// Job is one job of a pipeline, which runs in a fresh container of its
// own.
type Job struct {
	// Name is unique within the pipeline.
	Name string
	// Run is the bash script the job runs, which stops at the first command
	// that fails.
	Run string
	// Timeout is how long the job may run before it is stopped and fails.
	Timeout time.Duration
	// Services are the types of the project's services the job gets fresh
	// copies of, such as postgres. Nil when it has none, however the file
	// says so.
	Services []string
}

var (
	jobNamePattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	serviceTypePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// Parse reads a pipeline's YAML, refusing anything it does not know, so a
// misspelt key fails rather than quietly leaving a job out. Its errors say
// what is wrong and on which line, for the user to fix.
func Parse(data []byte) (*Config, error) {
	if len(data) > MaxConfigBytes {
		return nil, fmt.Errorf("the pipeline is %s, over the limit of %s", yamlstrict.SizeOf(len(data)), yamlstrict.SizeOf(MaxConfigBytes))
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the pipeline is empty: list its jobs under jobs")
		}
		return nil, yamlstrict.SyntaxError(err)
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, yamlstrict.SyntaxError(err)
		}
		return nil, yamlstrict.At(&next, "a pipeline is one YAML document, but another starts here")
	}
	if len(doc.Content) != 1 {
		return nil, errors.New("the pipeline is empty: list its jobs under jobs")
	}

	root := yamlstrict.Deref(doc.Content[0])
	if root.Kind == yaml.ScalarNode && root.ShortTag() == "!!null" {
		return nil, errors.New("the pipeline is empty: list its jobs under jobs")
	}
	fields, err := yamlstrict.Mapping(root, "the pipeline")
	if err != nil {
		return nil, err
	}
	var jobs *yaml.Node
	for _, f := range fields {
		if f.Key != "jobs" {
			return nil, yamlstrict.At(f.KeyNode, "unknown key %s: a pipeline has only jobs", yamlstrict.Quote(f.Key))
		}
		jobs = f.Value
	}
	if jobs == nil {
		return nil, yamlstrict.At(root, "the pipeline has no jobs: list them under jobs")
	}
	return parseJobs(jobs)
}

func parseJobs(n *yaml.Node) (*Config, error) {
	if yamlstrict.Deref(n).ShortTag() == "!!null" {
		return nil, yamlstrict.At(n, "jobs is empty: give each job a name and what it runs")
	}
	fields, err := yamlstrict.Mapping(n, "jobs")
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 {
		return nil, yamlstrict.At(n, "jobs is empty: give each job a name and what it runs")
	}
	if len(fields) > MaxJobs {
		return nil, yamlstrict.At(fields[MaxJobs].KeyNode, "a pipeline can have at most %d jobs", MaxJobs)
	}
	cfg := &Config{Jobs: make([]Job, 0, len(fields))}
	for _, f := range fields {
		if !jobNamePattern.MatchString(f.Key) {
			return nil, yamlstrict.At(f.KeyNode, "%s can't name a job: use up to 40 lowercase letters, digits, - and _, starting with a letter or digit", yamlstrict.Quote(f.Key))
		}
		job, err := parseJob(f.Key, f.Value)
		if err != nil {
			return nil, err
		}
		cfg.Jobs = append(cfg.Jobs, job)
	}
	return cfg, nil
}

func parseJob(name string, n *yaml.Node) (Job, error) {
	what := "job " + name
	fields, err := yamlstrict.Mapping(n, what)
	if err != nil {
		return Job{}, err
	}
	job := Job{Name: name, Timeout: DefaultTimeout}
	hasRun := false
	for _, f := range fields {
		v := yamlstrict.Deref(f.Value)
		switch f.Key {
		case "run":
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
				return Job{}, yamlstrict.At(f.Value, "%s: run must be the commands the job runs, as text", what)
			}
			if strings.TrimSpace(v.Value) == "" {
				return Job{}, yamlstrict.At(f.Value, "%s: run is empty", what)
			}
			if strings.ContainsRune(v.Value, 0) {
				return Job{}, yamlstrict.At(f.Value, "%s: run contains a NUL character", what)
			}
			job.Run, hasRun = v.Value, true
		case "timeout":
			d, err := parseTimeout(v)
			if err != nil {
				return Job{}, yamlstrict.At(f.Value, "%s: %v", what, err)
			}
			job.Timeout = d
		case "services":
			services, err := parseServices(what, f.Value)
			if err != nil {
				return Job{}, err
			}
			job.Services = services
		default:
			return Job{}, yamlstrict.At(f.KeyNode, "%s: unknown key %s: a job has run, timeout and services", what, yamlstrict.Quote(f.Key))
		}
	}
	if !hasRun {
		return Job{}, yamlstrict.At(n, "%s has nothing to run: add run with its commands", what)
	}
	return job, nil
}

func parseTimeout(v *yaml.Node) (time.Duration, error) {
	const want = "timeout must be a duration such as 10m or 1h"
	if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
		return 0, errors.New(want)
	}
	d, err := time.ParseDuration(strings.TrimSpace(v.Value))
	switch {
	case err != nil:
		return 0, errors.New(want)
	case d < MinTimeout:
		return 0, fmt.Errorf("timeout must be at least %s", formatDuration(MinTimeout))
	case d > MaxTimeout:
		return 0, fmt.Errorf("timeout can be at most %s", formatDuration(MaxTimeout))
	}
	return d, nil
}

func parseServices(what string, n *yaml.Node) ([]string, error) {
	v := yamlstrict.Deref(n)
	if v.ShortTag() == "!!null" {
		return nil, nil
	}
	if v.Kind != yaml.SequenceNode {
		return nil, yamlstrict.At(n, "%s: services must be a list of the project's services, such as [postgres]", what)
	}
	if len(v.Content) > maxJobServices {
		return nil, yamlstrict.At(n, "%s: a job can have at most %d services", what, maxJobServices)
	}
	var services []string
	for _, item := range v.Content {
		s := yamlstrict.Deref(item)
		if s.Kind != yaml.ScalarNode || s.ShortTag() != "!!str" || !serviceTypePattern.MatchString(s.Value) {
			return nil, yamlstrict.At(item, "%s: services lists the project's services by type, such as postgres", what)
		}
		for _, have := range services {
			if have == s.Value {
				return nil, yamlstrict.At(item, "%s lists the service %s twice", what, yamlstrict.Quote(s.Value))
			}
		}
		services = append(services, s.Value)
	}
	return services, nil
}

// formatDuration writes d as a user would, such as 1h or 1h30m, rather than
// Go's 1h0m0s.
func formatDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
