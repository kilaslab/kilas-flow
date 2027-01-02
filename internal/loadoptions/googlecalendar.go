package loadoptions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/kilaslab/kilas-flow/internal/credentials"
)

// GoogleCalendarsLoader lists the calendars in the credential's calendar list,
// valued by ID.
const GoogleCalendarsLoader = "googleCalendar.calendars"

// RegisterGoogleCalendar installs the list of calendars that the Google Calendar
// node and its trigger offer, read under the same checks as the Sheets pickers.
func RegisterGoogleCalendar(resolver *Resolver) error {
	if resolver == nil {
		return fmt.Errorf("an options resolver is required")
	}
	return resolver.RegisterInternal(GoogleCalendarsLoader, googleCalendars(newGoogleReader(resolver)))
}

func googleCalendars(google googleReader) InternalLoader {
	return func(ctx context.Context, scope Scope) (Result, error) {
		address := googleCalendarBase + "/users/me/calendarList"
		body, status, err := googleGet(ctx, google, scope, address, url.Values{"maxResults": {"250"}})
		if err != nil {
			return Result{}, err
		}
		if reason, err := googleRefused(scope, "Google Calendar", "the list of calendars", address, status, body); err != nil || reason != "" {
			return Result{Options: []Option{}, Reason: reason + ". Or choose By ID."}, err
		}
		var payload struct {
			Items []struct {
				ID      string `json:"id"`
				Summary string `json:"summary"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return Result{}, fmt.Errorf("Google's list of calendars was not JSON")
		}
		result := Result{Options: make([]Option, 0, len(payload.Items))}
		for _, calendar := range payload.Items {
			label := calendar.Summary
			if label == "" {
				label = calendar.ID
			}
			result.Options = append(result.Options, Option{Label: label, Value: calendar.ID})
		}
		if len(result.Options) == 0 && scope.Credential.Record.Type == credentials.GoogleServiceAccountType {
			// Sharing a calendar with an address does not put it in that
			// address's list, which for a person the invitation does.
			result.Reason = "Google lists no calendar for this service account, also when one is shared with it. " +
				"Choose By ID and give the calendar's ID; a personal calendar's ID is its owner's email address."
		}
		return result, nil
	}
}
