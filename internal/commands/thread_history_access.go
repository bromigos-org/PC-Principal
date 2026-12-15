package commands

import (
	"errors"
	"fmt"
)

var errThreadHistoryDenied = errors.New("thread history read refused")

type threadHistoryAccess struct {
	requesterID     string
	parentID        string
	canRead         bool
	checkMembership func() error // Set when a private thread requires membership.
}

// fetchAuthorizedThreadHistory runs the access checks before invoking the fetcher.
func fetchAuthorizedThreadHistory[M any](readAccess func() (threadHistoryAccess, error), fetch func() ([]M, error)) ([]M, error) {
	access, err := readAccess()
	if err != nil {
		return nil, err
	}
	if !access.canRead {
		return nil, fmt.Errorf("%w: requester %s lacks View Channel or Read Message History in %s", errThreadHistoryDenied, access.requesterID, access.parentID)
	}
	if access.checkMembership != nil {
		if err := access.checkMembership(); err != nil {
			return nil, err
		}
	}
	return fetch()
}
