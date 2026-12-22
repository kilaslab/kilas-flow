package nodes

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kilaslab/kilas-flow/internal/codingagent"
	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Agent Skill node gives a Coding Agent one skill: the folder format both
// agents read, a SKILL.md and whatever files it speaks of. One node is one
// skill, so the canvas says which an agent has.
const (
	AgentSkillExecutorID = "ai.agentSkill"
	AgentSkillNodeType   = "kilasflow.agentSkill"

	agentSkillKind       = "skill"
	agentSkillWritten    = "written"
	agentSkillRepository = "repository"
)

const agentSkillExample = `---
name: release-notes
description: Writes release notes from the git history. Use when asked for a changelog or release notes.
---

1. Read the commits since the last tag.
2. Group them into Added, Changed and Fixed.
3. Leave out anything a user would not notice.
`

func agentSkillNode() node.Definition {
	from := func(value string) []node.VisibilityCondition {
		return []node.VisibilityCondition{{Key: "source", Equals: value}}
	}
	return node.Definition{
		Type:        AgentSkillNodeType,
		Version:     workflow.V(1),
		DisplayName: "Agent Skill",
		Description: "Gives a Coding Agent one skill: instructions it loads when a task calls for them, with any scripts and files they use.",
		Category:    "AI",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:graduation-cap"},
		IconColor:   "#0f766e",
		Outputs:     []workflow.Port{{Name: "skill", Kind: workflow.ConnectionSkill}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "notice", Label: "A skill instructs the agent", Kind: node.PropertyNotice,
				Description: "Read one before you connect it. Its scripts are run by the agent itself, in its own shell, so they need a Coding Agent whose permission allows the command, and their interpreter on the machine the agent runs on.",
			},
			{
				Key: "source", Label: "Source", Kind: node.PropertyOptions, Default: agentSkillWritten,
				Options: []node.PropertyOption{
					{Label: "Written here", Value: agentSkillWritten},
					{Label: "Git repository", Value: agentSkillRepository},
				},
			},
			{
				Key: "skill", Label: "SKILL.md", Kind: node.PropertyString, Default: agentSkillExample,
				TypeOptions: &node.TypeOptions{Rows: 14},
				VisibleWhen: from(agentSkillWritten),
				Description: "The whole file: a name and a description between two lines of ---, then the instructions. The agent chooses a skill by its description, so say when to use it.",
			},
			{
				Key: "repositoryUrl", Label: "Repository", Kind: node.PropertyString, Default: "",
				VisibleWhen: from(agentSkillRepository),
				Description: "A public repository, as https://github.com/owner/repository.",
			},
			{
				Key: "path", Label: "Folder", Kind: node.PropertyString, Default: "",
				VisibleWhen: from(agentSkillRepository),
				Description: "The folder that holds the skill's SKILL.md, such as skills/pdf. Empty is the repository's root.",
			},
			{
				Key: "commit", Label: "Commit", Kind: node.PropertyString, Default: "",
				VisibleWhen: from(agentSkillRepository),
				Description: "The whole 40 character commit ID. The skill stays as it was at that commit until you change it here.",
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     AgentSkillExecutorID,
		Validate: func(n workflow.Node) error {
			_, err := agentSkillOf(n.Parameters)
			return err
		},
	}
}

// agentSkillOf reads the skill a node describes. All of it is the author's to
// write out: an agent does what a skill says.
func agentSkillOf(parameters map[string]any) (codingagent.Skill, error) {
	read := func(key string) (string, error) {
		if parameters[key] == nil {
			return "", nil
		}
		text, isText := parameters[key].(string)
		if !isText || strings.HasPrefix(text, "=") {
			return "", fmt.Errorf("write the skill's %s out; it cannot be an expression", key)
		}
		return strings.TrimSpace(text), nil
	}
	source, err := read("source")
	if err != nil {
		return codingagent.Skill{}, err
	}
	switch source {
	case "", agentSkillWritten:
		text, err := read("skill")
		if err != nil {
			return codingagent.Skill{}, err
		}
		return codingagent.Skill{Text: text}, codingagent.CheckSkillText(text)
	case agentSkillRepository:
		from := &codingagent.SkillSource{}
		for key, into := range map[string]*string{"repositoryUrl": &from.URL, "path": &from.Path, "commit": &from.Commit} {
			if *into, err = read(key); err != nil {
				return codingagent.Skill{}, err
			}
		}
		from.Path, from.Commit = strings.Trim(from.Path, "/"), strings.ToLower(from.Commit)
		return codingagent.Skill{Source: from}, codingagent.CheckSkillSource(*from)
	}
	return codingagent.Skill{}, fmt.Errorf("the source %.40q is not one this node knows", source)
}

// executeAgentSkill hands the agent the skill the node describes.
func executeAgentSkill(ctx context.Context, ir workflow.IRNode, _ workflow.NodeInput, _ engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := agentSkillOf(ir.Parameters); err != nil {
		return nil, fmt.Errorf("node %q: %w", ir.Name, err)
	}
	return workflow.NodeOutput{{{JSON: map[string]any{descriptorKey: map[string]any{
		"kind": agentSkillKind, "nodeName": ir.Name, "parameters": ir.Parameters,
	}}}}}, nil
}

// agentSkills reads the skills connected to an agent.
func agentSkills(items []workflow.Item) ([]codingagent.Skill, error) {
	var skills []codingagent.Skill
	for _, descriptor := range descriptorsFrom(items) {
		parameters, _ := descriptor["parameters"].(map[string]any)
		if textValue(descriptor["kind"], "") != agentSkillKind || parameters == nil {
			return nil, errors.New("the Skills port accepts only Agent Skill nodes")
		}
		skill, err := agentSkillOf(parameters)
		if err != nil {
			return nil, fmt.Errorf("skill %q: %w", textValue(descriptor["nodeName"], ""), err)
		}
		skills = append(skills, skill)
	}
	return skills, nil
}
