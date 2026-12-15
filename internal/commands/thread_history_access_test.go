package commands

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestPrivateThreadHistoryAccess(t *testing.T) {
	// Use the outcomes of the Discord adapter as inputs to the decision.
	// The REST fixture suite covers how those outcomes are obtained, including
	// HTTP 403 with Discord error code 50001 (Missing Access).
	botDenied := fmt.Errorf("%w: Discord denied bot access", errThreadHistoryDenied)
	notInvited := fmt.Errorf("%w: requester is not a member", errThreadHistoryDenied)

	for _, tc := range []struct {
		name               string
		canRead            bool
		readErr            error
		membershipErr      error
		wantErr            error
		wantMembershipRead bool
		wantMessages       []string
		wantFetches        int
	}{
		{
			name: "requester_can_read", canRead: true,
			wantMembershipRead: true, wantMessages: []string{"private history"}, wantFetches: 1,
		},
		{
			name: "requester_cannot_read", wantErr: errThreadHistoryDenied,
		},
		{
			name: "discord_denies_bot", readErr: botDenied, wantErr: botDenied,
		},
		{
			name: "requester_is_not_a_member", canRead: true,
			membershipErr: notInvited, wantErr: notInvited, wantMembershipRead: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var membershipRead bool
			var fetches int
			messages, err := fetchAuthorizedThreadHistory(func() (threadHistoryAccess, error) {
				if tc.readErr != nil {
					return threadHistoryAccess{}, tc.readErr
				}
				return threadHistoryAccess{
					requesterID: "requester", parentID: "parent", canRead: tc.canRead,
					checkMembership: func() error {
						membershipRead = true
						return tc.membershipErr
					},
				}, nil
			}, func() ([]string, error) {
				fetches++
				if !membershipRead {
					t.Error("history fetch preceded the private-thread membership check")
				}
				return []string{"private history"}, nil
			})
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error = %v, want %v", err, tc.wantErr)
			}
			if fetches != tc.wantFetches {
				t.Errorf("history fetches = %d, want %d", fetches, tc.wantFetches)
			}
			if membershipRead != tc.wantMembershipRead {
				t.Errorf("membership read = %t, want %t", membershipRead, tc.wantMembershipRead)
			}
			if !slices.Equal(messages, tc.wantMessages) {
				t.Errorf("messages = %q, want %q", messages, tc.wantMessages)
			}
		})
	}
}
