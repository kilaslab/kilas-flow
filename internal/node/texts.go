package node

import (
	"slices"

	propertypkg "github.com/kilaslab/kilas-flow/internal/property"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// OldResults is the setting that a step saved before 0.2.0 has where its results
// changed since. before says what the step still does.
func OldResults(before string) PropertyDefinition {
	return PropertyDefinition{
		Key: workflow.OldResultsSetting, Label: "Results as before 0.2.0", Kind: PropertyBoolean, Default: false,
		Description: "This step was saved before 0.2.0 and goes on as it did then. " + before + " Switch it off for the results of a new step.",
		VisibleWhen: []VisibilityCondition{{Key: workflow.OldResultsSetting, Equals: true}},
	}
}

// Nearly every node has one of these, so there is one of each.
var (
	readsTextsAsBefore = OldResults("A switch or a number that was written as text is read as it was then.")
	failsAsBefore      = OldResults("A switch or a number that was written as text is read as it was then. When the whole step fails, the item on its error output holds the error alone.")
)

// withOldResults gives every node with an on/off or a number setting the setting
// that says how it reads a text in one, and every node that can fail as a whole the
// one that says what its error output holds. A note has no settings and never runs.
func withOldResults(definition Definition) Definition {
	wholly := workflow.GivesOneErrorForAll(definition.Type)
	if len(definition.SharedSettings) == 0 || !takesSwitchesOrNumbers(definition.Parameters) && !wholly || slices.ContainsFunc(definition.SharedSettings, func(setting PropertyDefinition) bool {
		return setting.Key == workflow.OldResultsSetting
	}) {
		return definition
	}
	setting := readsTextsAsBefore
	if wholly {
		setting = failsAsBefore
	}
	definition.SharedSettings = append(slices.Clone(definition.SharedSettings), setting)
	return definition
}

func takesSwitchesOrNumbers(properties []PropertyDefinition) bool {
	return slices.ContainsFunc(properties, func(declared PropertyDefinition) bool {
		return declared.Kind == PropertyBoolean || declared.Kind == PropertyNumber || takesSwitchesOrNumbers(declared.Fields) ||
			slices.ContainsFunc(declared.Groups, func(group PropertyGroup) bool { return takesSwitchesOrNumbers(group.Fields) })
	})
}

func readTexts(definition Definition) func(map[string]any) (map[string]any, bool) {
	if !takesSwitchesOrNumbers(definition.Parameters) {
		return nil
	}
	return func(parameters map[string]any) (map[string]any, bool) {
		return propertypkg.ReadTexts(definition.Parameters, parameters, definition.Version.String())
	}
}

func unreadTexts(definition Definition) func(map[string]any) []workflow.UnreadText {
	return func(parameters map[string]any) []workflow.UnreadText {
		var unread []workflow.UnreadText
		for _, found := range propertypkg.UnreadTexts(definition.Parameters, parameters, definition.Version.String()) {
			takes := "a number"
			if found.Kind == PropertyBoolean {
				takes = "true or false"
			}
			unread = append(unread, workflow.UnreadText{Path: found.Path, Takes: takes})
		}
		return unread
	}
}
