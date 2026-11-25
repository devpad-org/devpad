package tools

import "testing"

func TestSummarizeFileRunsOnItsOwn(t *testing.T) {
	// Each call is a priced model request, which calls side by side could
	// make together past a budget each checked alone.
	if RunsConcurrently("summarize_file") {
		t.Fatal("summarize_file runs beside other calls")
	}
	for _, name := range []string{"read_file", "read_file_lines", "list_files", "search_files"} {
		if !RunsConcurrently(name) {
			t.Errorf("%s runs on its own", name)
		}
	}
}
