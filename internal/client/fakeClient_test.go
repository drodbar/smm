package client

import (
	"context"
	"errors"
	"testing"
)

func TestFakeClient_CurrentIsNewestVersion(t *testing.T) {
	versions, err := FakeClient{}.GetSecretVersions(context.Background(), "projects/test-project/secrets/a")
	if err != nil {
		t.Fatal(err)
	}

	var current []Version
	for _, v := range versions {
		if v.Current {
			current = append(current, v)
		}
	}
	if len(current) != 1 {
		t.Fatalf("want exactly one current version, got %+v", versions)
	}
	for _, v := range versions {
		if v.CreatedAt.After(current[0].CreatedAt) {
			t.Errorf("version %s is newer than current %s", v.ID, current[0].ID)
		}
	}
}

func TestFakeClient_RejectsEmptyVersionID(t *testing.T) {
	if _, err := (FakeClient{}).GetSecretVersion(context.Background(), "projects/test-project/secrets/a", ""); !errors.Is(err, errEmptyVersionID) {
		t.Errorf("GetSecretVersion: want errEmptyVersionID, got %v", err)
	}
}
