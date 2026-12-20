package agent

import "regexp"

// CredentialItem is a credential devpad stripped from a workspace as it
// became its project's workspace, back when workspaces without a project
// could be converted: its kind and where it was, never its value.
type CredentialItem struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Location string `json:"location"`
}

// urlUserinfo matches the userinfo of a URL anywhere in a string.
var urlUserinfo = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s]*@`)

// RedactURLCredentials removes the userinfo of every URL in s, so text from
// a workspace can be logged or shown without a token in it.
func RedactURLCredentials(s string) string {
	return urlUserinfo.ReplaceAllString(s, "$1")
}
