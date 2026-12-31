package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadYAML(t *testing.T, yaml string) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader(yaml)))
}

func getProject(t *testing.T, id string) Project {
	t.Helper()
	project, err := GetProject(id)
	require.NoError(t, err)
	return project
}

func TestGetProject(t *testing.T) {
	loadYAML(t, `
projects:
  - id: legacy
    type: gcp
  - id: untyped
  - id: alias
    type: gcp
    gcp:
      project: real-project
  - id: prod
    type: aws
    aws:
      profile: default
      region: eu-west-1
  - id: local
    type: yaml
    yaml:
      path: ~/secrets.yaml
  - id: env
    type: file
    file:
      paths:
        - pattern: /srv/*/
          file_types: [".env", ".env.*"]
          name: "[.] fileName"
  - id: typo
    type: gpc
`)

	assert.Equal(t, Project{ID: "legacy", Type: "gcp"}, getProject(t, "legacy"))
	assert.Equal(t, Project{ID: "untyped", Type: "gcp"}, getProject(t, "untyped"))
	assert.Equal(t, Project{ID: "not-in-config", Type: "gcp"}, getProject(t, "not-in-config"))
	assert.Equal(t, "gpc", getProject(t, "typo").Type)
	assert.Equal(t,
		Project{ID: "alias", Type: "gcp", GCP: &GCPSettings{Project: "real-project"}},
		getProject(t, "alias"))
	assert.Equal(t,
		Project{ID: "prod", Type: "aws", AWS: &AWSSettings{Profile: "default", Region: "eu-west-1"}},
		getProject(t, "prod"))
	assert.Equal(t,
		Project{ID: "local", Type: "yaml", YAML: &YAMLSettings{Path: "~/secrets.yaml"}},
		getProject(t, "local"))
	assert.Equal(t,
		Project{ID: "env", Type: "file", File: &FileSettings{Paths: []FilePattern{
			{Pattern: "/srv/*/", FileTypes: []string{".env", ".env.*"}, Name: "[.] fileName"},
		}}},
		getProject(t, "env"))
}

func TestGetProjectReportsMalformedConfig(t *testing.T) {
	loadYAML(t, "projects:\n  - id: broken\n    gcp: not-a-map\n")

	_, err := GetProject("broken")

	assert.ErrorContains(t, err, "invalid projects config")
}

func TestAddProjectIDLeavesMalformedConfigUntouched(t *testing.T) {
	loadYAML(t, "projects:\n  - id: broken\n    gcp: not-a-map\n")
	before := viper.Get("projects")

	AddProjectID("new")

	assert.Equal(t, before, viper.Get("projects"))
	_, err := GetProject("new")
	assert.ErrorContains(t, err, "invalid projects config")
}

func TestGCPProjectFallsBackToEntryID(t *testing.T) {
	assert.Equal(t, "legacy", Project{ID: "legacy"}.GCPProject())
	assert.Equal(t, "legacy", Project{ID: "legacy", GCP: &GCPSettings{}}.GCPProject())
	assert.Equal(t, "real", Project{ID: "alias", GCP: &GCPSettings{Project: "real"}}.GCPProject())
}

func TestAddProjectIDDefaultsToGcpAndKeepsExistingEntries(t *testing.T) {
	loadYAML(t, "projects:\n  - id: demo\n    type: fake\n")

	AddProjectID("demo")
	AddProjectID("new")

	assert.Equal(t, "fake", getProject(t, "demo").Type)
	assert.Equal(t, []string{"demo", "new"}, GetProjectIDs())
	assert.Equal(t, DefaultProjectType, getProject(t, "new").Type)
}

func TestSaveRoundTripsSettingsWithoutAddingEmptyBlocks(t *testing.T) {
	loadYAML(t, "projects:\n  - id: legacy\n    type: gcp\n  - id: alias\n    type: gcp\n    gcp:\n      project: real\n")
	AddProjectID("new")

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, viper.WriteConfigAs(file))
	written, err := os.ReadFile(file)
	require.NoError(t, err)

	assert.Equal(t, 1, strings.Count(string(written), "gcp:"), string(written))
	assert.NotContains(t, string(written), "aws:")
	loadYAML(t, string(written))
	assert.Equal(t, "real", getProject(t, "alias").GCPProject())
}

func TestAddProjectKeepsSettingsAndRefusesExistingIds(t *testing.T) {
	loadYAML(t, "projects:\n  - id: demo\n    type: fake\n")

	require.NoError(t, AddProject(Project{ID: "prod", Type: "aws", AWS: &AWSSettings{}}))
	err := AddProject(Project{ID: "demo", Type: "yaml", YAML: &YAMLSettings{Path: "/tmp/s.yaml"}})

	assert.ErrorContains(t, err, `project "demo" already exists`)
	assert.Equal(t, "fake", getProject(t, "demo").Type)
	assert.Equal(t, &AWSSettings{}, getProject(t, "prod").AWS)

	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, viper.WriteConfigAs(file))
	written, err := os.ReadFile(file)
	require.NoError(t, err)
	loadYAML(t, string(written))
	assert.NotNil(t, getProject(t, "prod").AWS, string(written))
}

func TestAddProjectLeavesMalformedConfigUntouched(t *testing.T) {
	loadYAML(t, "projects:\n  - id: broken\n    gcp: not-a-map\n")
	before := viper.Get("projects")

	err := AddProject(Project{ID: "new", Type: "fake"})

	assert.ErrorContains(t, err, "invalid projects config")
	assert.Equal(t, before, viper.Get("projects"))
}
