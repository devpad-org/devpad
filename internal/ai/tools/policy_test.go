package tools

import (
	"encoding/json"
	"testing"
)

func TestCommandNeedsSudoApproval(t *testing.T) {
	for command, want := range map[string]bool{
		"sudo apt-get install -y jq":          true,
		"/usr/bin/sudo apt-get install -y jq": true,
		"true;sudo apt-get install -y jq":     true,
		"make && sudo make install":           true,
		"echo ok|sudo tee /etc/hosts":         true,
		"(sudo id)":                           true,
		"$(which sudo) id":                    true,
		"`which sudo` id":                     true,
		"x=sudo; $x id":                       true,
		"\\sudo id":                           true,
		"su''do id":                           true,
		`"sudo" id`:                           true,
		"s\\udo id":                           true,
		"su\\\ndo id":                         true,
		"env FOO=1 sudo -E id":                true,
		"sudo\tid":                            true,
		"sudo-rs id":                          true,
		"cd /tmp\nsudo id":                    true,
		"go test ./...":                       false,
		"cat /etc/sudoers.d/devpad":           false,
		"cat /etc/sudo.conf":                  false,
		"grep -r pseudo .":                    false,
		"./configure --sudo=no":               false,
		"npm run build:sudo-free":             false,
		"visudo -c":                           false,
		"":                                    false,
	} {
		args, err := json.Marshal(map[string]string{"command": command})
		if err != nil {
			t.Fatal(err)
		}
		if got := CommandNeedsSudoApproval(string(args)); got != want {
			t.Errorf("%q: needs approval %t, want %t", command, got, want)
		}
	}
}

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
