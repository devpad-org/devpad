// Package yamlstrict reads the YAML files devpad takes from a repo, such
// as .devpad/pipeline.yml and .devpad/run.yml, strictly: a mapping's keys
// are plain names, given once, with no merge keys, and every error says on
// which line it is and quotes the file's text safely.
package yamlstrict

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Field is a key of a YAML mapping and its value.
type Field struct {
	Key     string
	KeyNode *yaml.Node
	Value   *yaml.Node
}

// Mapping lists a mapping's keys in order, refusing anything else, keys
// that are not plain names, a key given twice and merge keys, whose fields
// would come from somewhere a reader of the file does not see. A key is text
// or digits (a job may be named 2024): one YAML reads as something else,
// such as true, null or a tagged value, has to be quoted to be a name.
func Mapping(n *yaml.Node, what string) ([]Field, error) {
	m := Deref(n)
	if m.Kind != yaml.MappingNode {
		return nil, At(n, "%s must be a mapping of names to values", what)
	}
	fields := make([]Field, 0, len(m.Content)/2)
	seen := make(map[string]bool, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := Deref(m.Content[i])
		switch {
		case k.Kind != yaml.ScalarNode:
			return nil, At(k, "%s has a key that is not a name", what)
		case k.ShortTag() == "!!merge":
			return nil, At(k, "%s: merge keys (<<) aren't supported; write the fields out", what)
		case k.ShortTag() != "!!str" && k.ShortTag() != "!!int":
			return nil, At(k, "%s has a key that is not a name: %s (quote it to use it as one)", what, Quote(k.Value))
		case seen[k.Value]:
			return nil, At(k, "%s has %s twice", what, Quote(k.Value))
		}
		seen[k.Value] = true
		fields = append(fields, Field{Key: k.Value, KeyNode: k, Value: m.Content[i+1]})
	}
	return fields, nil
}

// Deref follows an alias to the node it names.
func Deref(n *yaml.Node) *yaml.Node {
	for i := 0; n.Kind == yaml.AliasNode && n.Alias != nil && i < 16; i++ {
		n = n.Alias
	}
	return n
}

// At is an error about what is on n's line.
func At(n *yaml.Node, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if n.Line > 0 {
		return fmt.Errorf("line %d: %s", n.Line, msg)
	}
	return errors.New(msg)
}

// MaxQuoted is the most of a file's own text an error quotes: a key can be
// as long as the file, and the error goes wherever the file's result
// does.
const MaxQuoted = 64

// Quote is s for an error, quoted with anything unprintable escaped, and
// cut short after MaxQuoted runes. Every string from the file that goes in
// an error goes through it.
func Quote(s string) string {
	if utf8.RuneCountInString(s) <= MaxQuoted {
		return strconv.Quote(s)
	}
	r := []rune(s)
	return strconv.Quote(string(r[:MaxQuoted])) + "…"
}

// SyntaxError is the YAML parser's error, without its package's name.
func SyntaxError(err error) error {
	return errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
}

// SizeOf is n bytes as a user reads a size.
func SizeOf(n int) string {
	if n < 1<<10 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%d KB", (n+1<<10-1)>>10)
}
