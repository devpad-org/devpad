package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// editWith runs edit_file with args on a file holding content, and returns
// what it wrote (nil when it wrote nothing) and its result.
func editWith(t *testing.T, content, args string) (*string, string, bool) {
	t.Helper()
	var written *string
	ops := &stubWorkspaceOps{
		readFileFn: func(_ context.Context, _, _ int64, path string) ([]byte, error) {
			if path != "f.go" {
				t.Fatalf("read %q", path)
			}
			return []byte(content), nil
		},
		writeFileFn: func(_ context.Context, _, _ int64, path string, data []byte) error {
			text := string(data)
			written = &text
			return nil
		},
	}
	result := NewWorkspaceExecutor(ops).ExecuteTool(context.Background(), toolReq(1, 2, "edit_file", []byte(args)))
	return written, result.Content, result.IsError
}

// numbered is n lines, "l01" first.
func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "l%02d\n", i)
	}
	return b.String()
}

func TestEditFileReplacesTextAndSaysWhereItLanded(t *testing.T) {
	written, content, isError := editWith(t, "a\nb\nc\n", `{"path":"f.go","old_text":"b","new_text":"B1\nB2"}`)
	if isError || written == nil || *written != "a\nB1\nB2\nc\n" {
		t.Fatalf("wrote %v: %q", written, content)
	}
	if content != "Edited f.go: lines 2–3." {
		t.Fatalf("got %q", content)
	}
	if _, content, _ := editWith(t, "a\nb\nc\n", `{"path":"f.go","old_text":"b\n","new_text":""}`); content != "Edited f.go: line 2." {
		t.Fatalf("a deletion, got %q", content)
	}
}

func TestEditFileMakesSeveralEditsInOrder(t *testing.T) {
	want := strings.Replace(strings.Replace(numbered(10), "l02\n", "x\ny\nz\n", 1), "l08", "eight", 1)
	for _, args := range []string{
		`{"path":"f.go","edits":[{"old_text":"l02\n","new_text":"x\ny\nz\n"},{"old_text":"l08","new_text":"eight"}]}`,
		// An edit before an earlier one moves where that one landed.
		`{"path":"f.go","edits":[{"old_text":"l08","new_text":"eight"},{"old_text":"l02\n","new_text":"x\ny\nz\n"}]}`,
		// Some models send the list as a JSON string.
		`{"path":"f.go","edits":"[{\"old_text\":\"l08\",\"new_text\":\"eight\"},{\"old_text\":\"l02\\n\",\"new_text\":\"x\\ny\\nz\\n\"}]"}`,
	} {
		written, content, isError := editWith(t, numbered(10), args)
		if isError || written == nil || *written != want {
			t.Fatalf("%s: wrote %v: %q", args, written, content)
		}
		if content != "Made 2 replacements in f.go: lines 2–4, 10." {
			t.Fatalf("%s: got %q", args, content)
		}
	}
}

func TestEditFileMakesNoEditWhenOneFails(t *testing.T) {
	written, content, isError := editWith(t, "a\nb\n", `{"path":"f.go","edits":[{"old_text":"a","new_text":"A"},{"old_text":"zzz","new_text":"Z"}]}`)
	if !isError || written != nil {
		t.Fatalf("wrote %v", written)
	}
	if !strings.HasPrefix(content, "Error: edit 2 of 2: old_text was not found") || !strings.HasSuffix(content, "No edits were made") {
		t.Fatalf("got %q", content)
	}
}

func TestEditFileReplacesEveryOccurrenceWhenAsked(t *testing.T) {
	written, content, _ := editWith(t, "foo bar foo\nkeep\nfoo\n", `{"path":"f.go","old_text":"foo","new_text":"baz","replace_all":true}`)
	if written == nil || *written != "baz bar baz\nkeep\nbaz\n" || content != "Made 3 replacements in f.go: lines 1, 3." {
		t.Fatalf("wrote %v: %q", written, content)
	}
	written, content, isError := editWith(t, "foo\nx\nfoo\n", `{"path":"f.go","old_text":"foo","new_text":"baz"}`)
	if !isError || written != nil || !strings.Contains(content, "old_text appears 2 times, at lines 1 and 3") || !strings.Contains(content, "replace_all") {
		t.Fatalf("an ambiguous edit wrote %v: %q", written, content)
	}
}

func TestEditFileKeepsWindowsLineEndings(t *testing.T) {
	written, _, isError := editWith(t, "a\r\nb\r\nc\r\n", `{"path":"f.go","old_text":"a\nb","new_text":"A\nB"}`)
	if isError || written == nil || *written != "A\r\nB\r\nc\r\n" {
		t.Fatalf("wrote %q", *written)
	}
}

func TestEditFileMatchesEachLineEndingOfAFileThatMixesThem(t *testing.T) {
	for _, c := range []struct{ args, want string }{
		// Lines with Unix endings match old_text as written, and keep them.
		{`{"path":"f.go","old_text":"b\nc","new_text":"B\nC"}`, "a\r\nB\nC\n"},
		// Lines with Windows endings match it with theirs, and keep them.
		{`{"path":"f.go","old_text":"a\nb","new_text":"A\nB"}`, "A\r\nB\nc\n"},
	} {
		written, content, isError := editWith(t, "a\r\nb\nc\n", c.args)
		if isError || written == nil || *written != c.want {
			t.Fatalf("%s: wrote %v: %q", c.args, written, content)
		}
	}
}

func TestEditFilePrefersOldTextAsWrittenInAFileThatMixesLineEndings(t *testing.T) {
	written, content, isError := editWith(t, "x\ny\nx\r\ny\r\n", `{"path":"f.go","old_text":"x\ny","new_text":"X\nY"}`)
	if isError || written == nil || *written != "X\nY\nx\r\ny\r\n" {
		t.Fatalf("wrote %v: %q", written, content)
	}
}

func TestEditFileGivesTextAddedWithinALineThatLinesEnding(t *testing.T) {
	file := "a\nfunc foo() {\n}\nwin\r\nend"
	for _, c := range []struct{ args, want string }{
		{`{"path":"f.go","old_text":"func foo() {","new_text":"func foo() {\n\tbar()"}`, "a\nfunc foo() {\n\tbar()\n}\nwin\r\nend"},
		{`{"path":"f.go","old_text":"win","new_text":"win\nmore"}`, "a\nfunc foo() {\n}\nwin\r\nmore\r\nend"},
		// A last line with no ending takes the ending of the line before.
		{`{"path":"f.go","old_text":"end","new_text":"more\nend"}`, "a\nfunc foo() {\n}\nwin\r\nmore\r\nend"},
		// new_text written with Windows endings keeps them, not doubled.
		{`{"path":"f.go","old_text":"win","new_text":"win\r\nmore"}`, "a\nfunc foo() {\n}\nwin\r\nmore\r\nend"},
	} {
		written, content, isError := editWith(t, file, c.args)
		if isError || written == nil || *written != c.want {
			t.Errorf("%s: wrote %q: %q", c.args, deref(written), content)
		}
	}
}

func TestEditFileListsTheLinesOfReplacementsOfDifferentLengths(t *testing.T) {
	// The second edit's replacements take their lines' endings, so differ
	// in length, and move the first edit's new text by both.
	written, content, isError := editWith(t, "x\r\nx\nlast\n",
		`{"path":"f.go","edits":[{"old_text":"last","new_text":"LAST"},{"old_text":"x","new_text":"y\nz","replace_all":true}]}`)
	if isError || written == nil || *written != "y\r\nz\r\ny\nz\nLAST\n" {
		t.Fatalf("wrote %q: %q", deref(written), content)
	}
	if want := "Made 3 replacements in f.go: lines 1–5."; content != want {
		t.Fatalf("got %q, want %q", content, want)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nothing>"
	}
	return *s
}

func TestEditFileTakesAnUnusedEditsParameter(t *testing.T) {
	// Some models fill each optional parameter, with null or nothing.
	for _, edits := range []string{`null`, `""`, `[]`} {
		written, content, isError := editWith(t, "a\nb\n", `{"path":"f.go","old_text":"b","new_text":"B","edits":`+edits+`}`)
		if isError || written == nil || *written != "a\nB\n" {
			t.Fatalf("edits %s: wrote %v: %q", edits, written, content)
		}
	}
}

func TestEditFileExplainsAMiss(t *testing.T) {
	file := "func a() {\n\treturn 1\n}\n\nx := 1\ny := 2\n"
	for _, tc := range []struct{ name, args, want string }{
		{"line numbers", `{"path":"f.go","old_text":"5: x := 1\n6: y := 2","new_text":"z"}`, "line numbers read_file shows"},
		{"whitespace", `{"path":"f.go","old_text":"func a() {\n    return 1\n}","new_text":"z"}`, "lines 1–3 match it except for whitespace, such as indentation, tabs or trailing spaces. They are, exactly:\nfunc a() {\n\treturn 1\n}"},
		{"first line", `{"path":"f.go","old_text":"x := 1\ny := 3","new_text":"z"}`, "Its first line is in the file, at line 5, but what follows it differs"},
		{"nothing", `{"path":"f.go","old_text":"nowhere","new_text":"z"}`, "old_text was not found in the file. Read it again"},
	} {
		written, content, isError := editWith(t, file, tc.args)
		if !isError || written != nil || !strings.Contains(content, tc.want) {
			t.Errorf("%s: wrote %v, got %q, want %q", tc.name, written, content, tc.want)
		}
	}
}

func TestEditFileRefusesConfusedArguments(t *testing.T) {
	for args, want := range map[string]string{
		`{"path":"f.go","old_text":"a","new_text":"b","edits":[{"old_text":"a","new_text":"b"}]}`: "not both",
		`{"path":"f.go","old_text":"a","new_text":"a"}`:                                           "the same",
		`{"path":"f.go"}`:                            "old_text are required",
		`{"old_text":"a","new_text":"b"}`:            "path is required",
		`{"path":"f.go","edits":[{"new_text":"b"}]}`: "old_text is required",
	} {
		if written, content, isError := editWith(t, "a\n", args); !isError || written != nil || !strings.Contains(content, want) {
			t.Errorf("%s: wrote %v, got %q, want %q", args, written, content, want)
		}
	}
}

func TestShiftOffsetMovesOffsetsInsideReplacedText(t *testing.T) {
	// "aaXXbb": XX at 2 replaced by "Y".
	for _, tc := range []struct {
		x, want int
		end     bool
	}{{1, 1, false}, {2, 2, false}, {3, 2, false}, {3, 3, true}, {4, 3, false}, {6, 5, false}} {
		if got := shiftOffset(tc.x, []int{2}, 2, []editRange{{2, 3}}, tc.end); got != tc.want {
			t.Errorf("shiftOffset(%d, end=%t) = %d, want %d", tc.x, tc.end, got, tc.want)
		}
	}
}

func TestShiftOffsetAgreesWithShiftingOneReplacementAtATime(t *testing.T) {
	// slowShift shifts x past each replacement in turn.
	slowShift := func(x int, offsets []int, oldLen int, newLens []int, end bool) int {
		shift := 0
		for k, off := range offsets {
			switch {
			case x <= off:
				return x + shift
			case x >= off+oldLen:
				shift += newLens[k] - oldLen
			case end:
				return off + shift + newLens[k]
			default:
				return off + shift
			}
		}
		return x + shift
	}
	for _, tc := range []struct {
		oldLen  int
		newLens []int
	}{
		{1, []int{1, 1, 1, 1, 1}},
		{1, []int{3, 3, 3, 3, 3}},
		{3, []int{0, 0, 0, 0, 0}},
		{4, []int{2, 2, 2, 2, 2}},
		// Replacements that take their lines' endings differ in length.
		{1, []int{3, 4, 3, 4, 4}},
		{4, []int{5, 0, 6, 5, 6}},
	} {
		oldLen := tc.oldLen
		// Replacements back to back and apart, as indexesOf finds them.
		offsets := []int{0, oldLen, 2*oldLen + 1, 3*oldLen + 6, 4*oldLen + 12}
		added := make([]editRange, len(offsets))
		shift := 0
		for k, off := range offsets {
			added[k] = editRange{off + shift, off + shift + tc.newLens[k]}
			shift += tc.newLens[k] - oldLen
		}
		for x := 0; x <= 5*oldLen+14; x++ {
			for _, end := range []bool{false, true} {
				if got, want := shiftOffset(x, offsets, oldLen, added, end), slowShift(x, offsets, oldLen, tc.newLens, end); got != want {
					t.Errorf("shiftOffset(%d, %v, %d, %v, end=%t) = %d, want %d", x, offsets, oldLen, tc.newLens, end, got, want)
				}
			}
		}
	}
}

func TestEditFileReplacesEveryOneOfVeryManyQuickly(t *testing.T) {
	// Each replacement's line counted from the start of the file read
	// about 10^11 bytes here; once through the file reads a megabyte.
	const lines = 500_000
	written, content, isError := editWith(t, strings.Repeat("x\n", lines),
		`{"path":"f.go","edits":[{"old_text":"x","new_text":"yy","replace_all":true},{"old_text":"y","new_text":"z","replace_all":true}]}`)
	if isError || written == nil || *written != strings.Repeat("zz\n", lines) {
		t.Fatalf("got %q", content)
	}
	// The first edit makes one replacement a line, and the second two.
	if want := fmt.Sprintf("Made %d replacements in f.go: lines 1–%d.", 3*lines, lines); content != want {
		t.Fatalf("got %q, want %q", content, want)
	}
}
