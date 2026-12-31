package provider

import (
	"path/filepath"
	"strings"
	"testing"

	"smm/internal/config"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useConfig(t *testing.T, yaml string) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	require.NoError(t, viper.ReadConfig(strings.NewReader(yaml)))
}

func TestParseSpecBuildsTheSettingsEachProviderRequires(t *testing.T) {
	specs := map[string]config.Project{
		"prod aws":                       {ID: "prod", Type: "aws", AWS: &config.AWSSettings{}},
		"prod aws eu-west-1":             {ID: "prod", Type: "aws", AWS: &config.AWSSettings{Region: "eu-west-1"}},
		"prod aws eu-west-1 admin":       {ID: "prod", Type: "aws", AWS: &config.AWSSettings{Region: "eu-west-1", Profile: "admin"}},
		"notes yaml ~/my secrets.yml":    {ID: "notes", Type: "yaml", YAML: &config.YAMLSettings{Path: "~/my secrets.yml"}},
		"notes yaml  ~/my  secrets.yml ": {ID: "notes", Type: "yaml", YAML: &config.YAMLSettings{Path: "~/my  secrets.yml"}},
		"envs file /srv/*/ .env *.key": {ID: "envs", Type: "file", File: &config.FileSettings{Paths: []config.FilePattern{
			{Pattern: "/srv/*/", FileTypes: []string{".env", "*.key"}},
		}}},
		"demo fake":           {ID: "demo", Type: "fake"},
		"  legacy   gcp  ":    {ID: "legacy", Type: "gcp"},
		"alias gcp real-proj": {ID: "alias", Type: "gcp", GCP: &config.GCPSettings{Project: "real-proj"}},
	}

	for spec, want := range specs {
		got, err := ParseSpec(spec)

		require.NoError(t, err, spec)
		assert.Equal(t, want, got, spec)
		assert.Contains(t, registry, got.Type, spec)
	}
}

func TestParseSpecRejectsWhatTheProviderCouldNotUse(t *testing.T) {
	rejected := map[string]string{
		"notes":                  "expected id",
		"notes yaml":             "yaml needs a file path",
		"envs file":              "file needs a directory pattern and file types",
		"envs file /srv/*/":      "file needs a directory pattern and file types",
		"prod aws r p extra":     "aws takes at most a region and a profile",
		"alias gcp real another": "gcp takes at most a project",
		"demo fake extra":        "fake takes no settings",
		"prod azure":             `unknown provider type "azure"`,
	}

	for spec, message := range rejected {
		_, err := ParseSpec(spec)

		assert.ErrorContains(t, err, message, spec)
	}
}

func TestParsedSpecsAreAcceptedByTheirProvider(t *testing.T) {
	dir := t.TempDir()

	for _, spec := range []string{
		"notes yaml " + filepath.Join(dir, "secrets.yaml"),
		"envs file " + dir + " .env",
		"demo fake",
	} {
		project, err := ParseSpec(spec)
		require.NoError(t, err, spec)

		built, err := New(project)

		require.NoError(t, err, spec)
		require.NoError(t, built.Close(), spec)
	}
}

func TestResolveReturnsABareIdWithoutTouchingTheConfig(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")

	for _, input := range []string{"demo", " new-gcp-project "} {
		id, added, err := Resolve(input)

		require.NoError(t, err)
		assert.False(t, added)
		assert.Equal(t, strings.TrimSpace(input), id)
	}
	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
}

func TestResolveRejectsAnEmptyId(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")

	for _, input := range []string{"", "   "} {
		_, added, err := Resolve(input)

		assert.EqualError(t, err, "enter a project id")
		assert.False(t, added)
	}
	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
}

func TestResolveAddsASpecToTheConfig(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")

	id, added, err := Resolve("notes yaml /tmp/secrets.yaml")

	require.NoError(t, err)
	assert.True(t, added)
	assert.Equal(t, "notes", id)
	project, err := config.GetProject("notes")
	require.NoError(t, err)
	assert.Equal(t, config.Project{ID: "notes", Type: "yaml", YAML: &config.YAMLSettings{Path: "/tmp/secrets.yaml"}}, project)
}

func TestResolveNeverRewritesAnExistingProject(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")

	_, added, err := Resolve("demo yaml /tmp/secrets.yaml")

	assert.ErrorContains(t, err, `project "demo" already exists`)
	assert.False(t, added)
	project, getErr := config.GetProject("demo")
	require.NoError(t, getErr)
	assert.Equal(t, config.Project{ID: "demo", Type: "fake"}, project)
}

func TestResolveLeavesTheConfigAloneWhenTheSpecIsInvalid(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")

	_, _, err := Resolve("notes yaml")

	assert.Error(t, err)
	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
}

func TestResolveRejectsAnAwsProjectWithNoRegion(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")
	missing := filepath.Join(t.TempDir(), "none")
	for key, value := range map[string]string{
		"AWS_REGION": "", "AWS_DEFAULT_REGION": "", "AWS_PROFILE": "",
		"AWS_CONFIG_FILE": missing, "AWS_SHARED_CREDENTIALS_FILE": missing,
	} {
		t.Setenv(key, value)
	}

	_, added, err := Resolve("prod aws")

	assert.ErrorContains(t, err, "no AWS region")
	assert.False(t, added)
	assert.Equal(t, []string{"demo"}, config.GetProjectIDs())
}

func TestResolveReportsAnExistingIdBeforeBuildingTheClient(t *testing.T) {
	useConfig(t, "projects:\n  - {id: demo, type: fake}\n")
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(t.TempDir(), "none"))

	_, _, err := Resolve("demo aws")

	assert.ErrorContains(t, err, `project "demo" already exists`)
}
