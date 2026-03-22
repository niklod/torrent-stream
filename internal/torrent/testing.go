package torrent

import "time"

// NewTestTorrent creates a minimal ActiveTorrent for use in tests.
// It has no real anacrolix torrent underneath and should only be used
// to test code that accesses exported fields like ID and AddedAt.
func NewTestTorrent(id string, addedAt time.Time) *ActiveTorrent {
	return &ActiveTorrent{
		ID:      id,
		AddedAt: addedAt,
		status:  StatusFetchingMetadata,
	}
}
