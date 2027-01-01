package config

import (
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

func TestAddProjectIDLeavesMalformedConfigUntouched(t *testing.T) {
	loadYAML(t, "projects:\n  - id: broken\n    type:\n      not: a-string\n")
	before := viper.Get("projects")

	AddProjectID("new")

	assert.Equal(t, before, viper.Get("projects"))
}
