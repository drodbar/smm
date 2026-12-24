package client

import (
	"errors"
	"time"
)

var errEmptyVersionID = errors.New("version ID is required")

type Version struct {
	ID        VersionID
	Current   bool
	State     string
	CreatedAt time.Time
}

func markNewestCurrent(versions []Version) {
	newest := -1
	for i, v := range versions {
		if newest < 0 || v.CreatedAt.After(versions[newest].CreatedAt) {
			newest = i
		}
	}
	if newest >= 0 {
		versions[newest].Current = true
	}
}
