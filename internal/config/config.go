package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

const DefaultProjectType = "gcp"

type Project struct {
	ID   string        `yaml:"id" json:"id"`
	Type string        `yaml:"type" json:"type"`
	GCP  *GCPSettings  `yaml:"gcp,omitempty" json:"gcp,omitempty"`
	AWS  *AWSSettings  `yaml:"aws,omitempty" json:"aws,omitempty"`
	YAML *YAMLSettings `yaml:"yaml,omitempty" json:"yaml,omitempty"`
	File *FileSettings `yaml:"file,omitempty" json:"file,omitempty"`
}

type YAMLSettings struct {
	Path string `yaml:"path" json:"path"`
}

type FileSettings struct {
	Paths []FilePattern `yaml:"paths" json:"paths"`
}

type FilePattern struct {
	Pattern string `yaml:"pattern" json:"pattern"`
	// viper decodes with mapstructure, which ignores yaml tags and cannot match
	// the underscore on its own.
	FileTypes []string `yaml:"file_types" json:"file_types" mapstructure:"file_types"`
	Name      string   `yaml:"name,omitempty" json:"name,omitempty"`
}

type GCPSettings struct {
	Project string `yaml:"project" json:"project"`
}

type AWSSettings struct {
	Profile string `yaml:"profile,omitempty" json:"profile,omitempty"`
	Region  string `yaml:"region" json:"region"`
}

// GCPProject falls back to the entry ID, which is how configs written before
// per-provider settings name their project.
func (p Project) GCPProject() string {
	if p.GCP != nil && p.GCP.Project != "" {
		return p.GCP.Project
	}
	return p.ID
}

func Load() error {
	configPath := filepath.Join(os.Getenv("HOME"), ".config", "smm")
	configFile := filepath.Join(configPath, "config.yaml")

	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		err = os.MkdirAll(configPath, 0700)
		if err != nil {
			log.Fatal().Err(err).Msg("Error creating config directory")
			return err
		}
	}

	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(configPath)
	viper.SetDefault("projects", []Project{})

	if _, err := os.Stat(configFile); os.IsNotExist(err) {
		err = viper.WriteConfigAs(configFile)
		if err != nil {
			log.Fatal().Err(err).Msg("Error writing config file")
			return err
		}
	} else {
		err = viper.ReadInConfig()
		if err != nil {
			log.Fatal().Err(err).Msg("Error reading config file")
			return err
		}
	}

	return nil
}

func Save() error {
	return viper.WriteConfig()
}

func GetSelectedProjectId() string {
	return viper.GetString("selected")
}

func SetSelectedProject(projectId string) {
	viper.Set("selected", projectId)
}

func GetProjectIDs() []string {
	var projects []Project
	err := viper.UnmarshalKey("projects", &projects)
	if err != nil {
		return []string{}
	}

	ids := make([]string, len(projects))
	for i, project := range projects {
		ids[i] = project.ID
	}
	return ids
}

// AddProjectID ignores AddProject's errors: an existing id is simply kept, and
// on a malformed config saving a reset list would wipe the user's projects;
// GetProject reports that error instead.
func AddProjectID(projectId string) {
	_ = AddProject(Project{ID: projectId, Type: DefaultProjectType})
}

// AddProject refuses an id that is already configured, so a spec typed for an
// existing project never rewrites its entry.
func AddProject(project Project) error {
	var projects []Project
	if err := viper.UnmarshalKey("projects", &projects); err != nil {
		return fmt.Errorf("invalid projects config: %w", err)
	}

	for _, existing := range projects {
		if existing.ID == project.ID {
			return fmt.Errorf("project %q already exists", project.ID)
		}
	}

	viper.Set("projects", append(projects, project))
	return nil
}

// GetProject returns the configured entry for projectId. Ids that are not in
// the config (e.g. passed with -p) and entries without a type are treated as
// DefaultProjectType so config files predating multi-provider keep working.
func GetProject(projectId string) (Project, error) {
	var projects []Project
	if err := viper.UnmarshalKey("projects", &projects); err != nil {
		return Project{}, fmt.Errorf("invalid projects config: %w", err)
	}

	for _, project := range projects {
		if project.ID == projectId {
			if project.Type == "" {
				project.Type = DefaultProjectType
			}
			return project, nil
		}
	}
	return Project{ID: projectId, Type: DefaultProjectType}, nil
}

func GetLogPath() string {
	return viper.GetString("logPath")
}

func ExpermientalEnabled() bool {
	return viper.GetBool("experimental")
}
