package client

import (
	"testing"
	"time"
)

func TestMarkNewestCurrent(t *testing.T) {
	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	versions := []Version{
		{ID: "1", CreatedAt: base},
		{ID: "3", CreatedAt: base.Add(2 * time.Hour)},
		{ID: "2", CreatedAt: base.Add(time.Hour)},
	}

	markNewestCurrent(versions)

	for _, v := range versions {
		if v.Current != (v.ID == "3") {
			t.Errorf("version %s: Current = %v", v.ID, v.Current)
		}
	}
}

func TestMarkNewestCurrent_Empty(t *testing.T) {
	markNewestCurrent(nil)
}
