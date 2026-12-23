package webhook

import "github.com/kilaslab/kilas-flow/internal/property"

// SendAndWaitLimitFields are the settings of n8n's options.limitWaitTime, for
// every channel that sends and waits.
func SendAndWaitLimitFields() []property.PropertyDefinition {
	shownFor := func(limitType string) []property.VisibilityCondition {
		return []property.VisibilityCondition{{Key: "limitType", Equals: limitType}}
	}
	return []property.PropertyDefinition{
		{
			Key: "limitType", Label: "Limit type", Kind: property.KindOptions, Default: "afterTimeInterval",
			Options: []property.PropertyOption{
				{Label: "After time interval", Value: "afterTimeInterval"},
				{Label: "At specified time", Value: "atSpecifiedTime"},
			},
		},
		{
			Key: "resumeAmount", Label: "Limit amount", Kind: property.KindNumber, Default: 1,
			Description: "How long to wait for the answer. Supports expressions.",
			VisibleWhen: shownFor("afterTimeInterval"),
		},
		{
			Key: "resumeUnit", Label: "Limit unit", Kind: property.KindOptions, Default: "hours",
			Options: []property.PropertyOption{
				{Label: "Seconds", Value: "seconds"},
				{Label: "Minutes", Value: "minutes"},
				{Label: "Hours", Value: "hours"},
				{Label: "Days", Value: "days"},
			},
			VisibleWhen: shownFor("afterTimeInterval"),
		},
		{
			Key: "maxDateAndTime", Label: "Limit at", Kind: property.KindString,
			Description: "When the limit passes. Write the offset (2027-01-01T09:00:00+07:00) so the instant is " +
				"unambiguous; without one it is UTC. A time already past fails the node before it asks. Supports expressions.",
			VisibleWhen: shownFor("atSpecifiedTime"),
		},
	}
}

// SendAndWaitApprovalFields are the settings of n8n's approvalOptions, which
// says how many buttons the message has and what they read.
func SendAndWaitApprovalFields(approve, disapprove string) []property.PropertyDefinition {
	double := []property.VisibilityCondition{{Key: "approvalType", Equals: "double"}}
	style := []property.PropertyOption{{Label: "Primary", Value: "primary"}, {Label: "Secondary", Value: "secondary"}}
	return []property.PropertyDefinition{
		{
			Key: "approvalType", Label: "Buttons", Kind: property.KindOptions, Default: "single",
			Options: []property.PropertyOption{
				{Label: "Approve only", Value: "single"},
				{Label: "Approve and disapprove", Value: "double"},
			},
		},
		{Key: "approveLabel", Label: "Approve Label", Kind: property.KindString, Default: approve},
		{Key: "buttonApprovalStyle", Label: "Approve Style", Kind: property.KindOptions, Default: "primary", Options: style},
		{Key: "disapproveLabel", Label: "Disapprove Label", Kind: property.KindString, Default: disapprove, VisibleWhen: double},
		{Key: "buttonDisapprovalStyle", Label: "Disapprove Style", Kind: property.KindOptions, Default: "secondary", Options: style, VisibleWhen: double},
	}
}
