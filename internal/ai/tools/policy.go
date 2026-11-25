package tools

import (
	"encoding/json"
	"regexp"
	"strings"
)

type runCommandParams struct {
	Command string `json:"command"`
}

// CommandFromArgs extracts the shell command from encoded command-tool args.
func CommandFromArgs(args string) string {
	var params runCommandParams
	if err := json.Unmarshal([]byte(args), &params); err != nil {
		return ""
	}

	return params.Command
}

// sudoWord matches sudo as a word of its own: after a separator such as ;
// or |, in $( ), at the end of a path such as /usr/bin/sudo, or assigned
// to a variable, and sudo-rs too. It is not part of a longer name, such as
// sudoers or pseudo, nor a flag such as --sudo.
var sudoWord = regexp.MustCompile(`(?:^|[^\w.-])sudo(?:-rs)?(?:$|[^\w.-])`)

// shellQuoting is what the shell removes from a word before running it: a
// backslash before a newline joins lines, and quotes and backslashes go,
// so that su""do, 'sudo' and s\udo all run sudo.
var shellQuoting = strings.NewReplacer("\\\n", "", `\`, "", `"`, "", "'", "")

// CommandNeedsSudoApproval returns whether the encoded command-tool args
// require approval: whether the command, once its quoting is removed, names
// sudo as a word. It sees a sudo written in the command, quoted or not, but
// not one the command builds as it runs or that a script it runs calls.
func CommandNeedsSudoApproval(args string) bool {
	command := CommandFromArgs(args)
	if command == "" {
		return false
	}
	return sudoWord.MatchString(shellQuoting.Replace(command))
}

// ToolCallNeedsSudoApproval returns whether a tool call should require user approval.
func ToolCallNeedsSudoApproval(toolName, args string) bool {
	switch toolName {
	case "run_command", "start_command":
		return CommandNeedsSudoApproval(args)
	default:
		return false
	}
}

// concurrentTools are built-in tools that only read the workspace, so that
// calls to them in one response can run at the same time. summarize_file
// reads too, but is left out: each call is a priced model request, and a
// budget is checked before a request rather than held for it, so calls
// side by side could all pass the check and together spend past it.
var concurrentTools = map[string]bool{
	"read_file":       true,
	"read_file_lines": true,
	"list_files":      true,
	"search_files":    true,
}

// RunsConcurrently reports whether a call to the tool may run at the same
// time as the calls to such tools beside it in one response. A run of them
// changes nothing another reads, so their results are the same in any
// order.
func RunsConcurrently(toolName string) bool {
	return concurrentTools[toolName]
}
