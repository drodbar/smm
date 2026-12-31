package provider

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"smm/internal/config"
)

// SpecUsage is short enough to fit the project selector modal.
const SpecUsage = "id [aws|yaml|file|gcp] [settings]"

var specSettings = map[string]func(project *config.Project, settings []string, rest string) error{
	config.DefaultProjectType: func(project *config.Project, settings []string, _ string) error {
		if len(settings) > 1 {
			return errors.New("gcp takes at most a project: <id> gcp [gcp-project]")
		}
		if len(settings) == 1 {
			project.GCP = &config.GCPSettings{Project: settings[0]}
		}
		return nil
	},
	"aws": func(project *config.Project, settings []string, _ string) error {
		if len(settings) > 2 {
			return errors.New("aws takes at most a region and a profile: <id> aws [region] [profile]")
		}
		project.AWS = &config.AWSSettings{}
		if len(settings) > 0 {
			project.AWS.Region = settings[0]
		}
		if len(settings) > 1 {
			project.AWS.Profile = settings[1]
		}
		return nil
	},
	"yaml": func(project *config.Project, settings []string, rest string) error {
		if len(settings) == 0 {
			return errors.New("yaml needs a file path: <id> yaml <path>")
		}
		// Taken as typed: splitting on spaces would collapse runs of them in the path.
		project.YAML = &config.YAMLSettings{Path: rest}
		return nil
	},
	"file": func(project *config.Project, settings []string, _ string) error {
		if len(settings) < 2 {
			return errors.New("file needs a directory pattern and file types: <id> file <pattern> <file-type>...")
		}
		project.File = &config.FileSettings{Paths: []config.FilePattern{
			{Pattern: settings[0], FileTypes: settings[1:]},
		}}
		return nil
	},
	"fake": func(project *config.Project, settings []string, _ string) error {
		if len(settings) > 0 {
			return errors.New("fake takes no settings: <id> fake")
		}
		return nil
	},
}

// ParseSpec reads "<id> <type> [settings]", the one-line form used to add a
// project without editing the config file.
func ParseSpec(spec string) (config.Project, error) {
	fields := strings.Fields(spec)
	if len(fields) < 2 {
		return config.Project{}, fmt.Errorf("expected %s", SpecUsage)
	}
	project := config.Project{ID: fields[0], Type: fields[1]}
	settings, known := specSettings[project.Type]
	if !known {
		return config.Project{}, fmt.Errorf("unknown provider type %q: use gcp, aws, yaml, file or fake", project.Type)
	}
	if err := settings(&project, fields[2:], afterFields(spec, 2)); err != nil {
		return config.Project{}, err
	}
	return project, nil
}

// Resolve turns what the user typed into the project id to open. A bare id is
// returned as is, so existing projects and plain GCP ids keep working; a full
// spec is added to the config first and reported through added, which tells
// the caller the config needs saving.
func Resolve(input string) (id string, added bool, err error) {
	if strings.TrimSpace(input) == "" {
		return "", false, errors.New("enter a project id")
	}
	if len(strings.Fields(input)) < 2 {
		return strings.TrimSpace(input), false, nil
	}
	project, err := ParseSpec(input)
	if err != nil {
		return "", false, err
	}
	// Building the client catches what parsing cannot, such as an aws project
	// with no region anywhere, which would otherwise be saved and then fail on
	// every open. gcp has no required setting, so building it would only test
	// the local credentials.
	if slices.Contains(config.GetProjectIDs(), project.ID) {
		return "", false, fmt.Errorf("project %q already exists", project.ID)
	}
	if project.Type != config.DefaultProjectType {
		built, err := New(project)
		if err != nil {
			return "", false, err
		}
		_ = built.Close()
	}
	if err := config.AddProject(project); err != nil {
		return "", false, err
	}
	return project.ID, true, nil
}

func afterFields(spec string, n int) string {
	rest := strings.TrimLeftFunc(spec, unicode.IsSpace)
	for range n {
		end := strings.IndexFunc(rest, unicode.IsSpace)
		if end < 0 {
			return ""
		}
		rest = strings.TrimLeftFunc(rest[end:], unicode.IsSpace)
	}
	return strings.TrimRightFunc(rest, unicode.IsSpace)
}
