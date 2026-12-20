package project

import (
	"testing"

	"github.com/devpad-org/devpad/internal/agent"
)

// AGENTS.md at the root and everything under a skills root are agent
// instructions; a file that only looks like one is not.
func TestIsInstructionPath(t *testing.T) {
	for path, want := range map[string]bool{
		"AGENTS.md":                       true,
		".devpad/skills":                  true,
		".devpad/skills/deploy/SKILL.md":  true,
		".claude/skills/x/scripts/run.sh": true,
		"docs/AGENTS.md":                  false,
		"AGENTS.md.bak":                   false,
		"agents.md":                       false,
		".devpad/skillset/x/SKILL.md":     false,
		".devpad/pipeline.yml":            false,
		".claude/settings.json":           false,
		"CLAUDE.md":                       false,
	} {
		if got := IsInstructionPath(path); got != want {
			t.Errorf("IsInstructionPath(%q) = %v, want %v", path, got, want)
		}
	}
}

// A change touches agent instructions whether it adds, changes or deletes
// one, or renames a file onto or away from one.
func TestChangedInstructions(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files []agent.RepoDiffFile
		want  string
	}{
		{name: "none", files: []agent.RepoDiffFile{{Path: "main.go", Status: "M"}}},
		{name: "AGENTS.md", files: []agent.RepoDiffFile{{Path: "main.go", Status: "M"}, {Path: "AGENTS.md", Status: "M"}}, want: "AGENTS.md"},
		{name: "a skill added", files: []agent.RepoDiffFile{{Path: ".claude/skills/x/SKILL.md", Status: "A"}}, want: ".claude/skills/x/SKILL.md"},
		{name: "renamed away", files: []agent.RepoDiffFile{{Path: "docs/agents.md", OldPath: "AGENTS.md", Status: "R"}}, want: "AGENTS.md"},
		{name: "renamed onto", files: []agent.RepoDiffFile{{Path: ".devpad/skills/x/SKILL.md", OldPath: "notes.md", Status: "R"}}, want: ".devpad/skills/x/SKILL.md"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ChangedInstructions(tt.files); got != tt.want {
				t.Fatalf("ChangedInstructions = %q, want %q", got, tt.want)
			}
		})
	}
}

// Every steering path is a pipeline file or agent instructions, and an
// automatic merge keeps every one of each.
func TestSteeringPathsCoverThePipelineAndInstructions(t *testing.T) {
	paths := SteeringPaths()
	for _, p := range paths {
		if !IsPipelineFile(p) && !IsInstructionPath(p) {
			t.Errorf("%s is neither a pipeline file nor agent instructions", p)
		}
	}
	want := append(append(PipelineFiles(), AgentsFile), SkillRoots()...)
	if len(paths) != len(want) {
		t.Fatalf("SteeringPaths = %v, want %v", paths, want)
	}
}
