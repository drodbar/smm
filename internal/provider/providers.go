package provider

import (
	"fmt"

	"smm/internal/client"
	"smm/internal/config"
)

func init() {
	Register(config.DefaultProjectType, func(project config.Project) (client.Client, error) {
		return client.NewGcp(project.GCPProject())
	})
	Register("aws", func(project config.Project) (client.Client, error) {
		if project.AWS == nil {
			return nil, fmt.Errorf("aws project %q needs an aws: block", project.ID)
		}
		return client.NewAws(project.AWS.Profile, project.AWS.Region)
	})
	Register("fake", func(project config.Project) (client.Client, error) {
		return client.NewFakeClient(project.ID)
	})
	Register("yaml", func(project config.Project) (client.Client, error) {
		if project.YAML == nil || project.YAML.Path == "" {
			return nil, fmt.Errorf("yaml project %q needs yaml.path", project.ID)
		}
		return client.NewYamlFile(project.YAML.Path)
	})
	Register("file", func(project config.Project) (client.Client, error) {
		if project.File == nil || len(project.File.Paths) == 0 {
			return nil, fmt.Errorf("file project %q needs file.paths", project.ID)
		}
		paths := make([]client.PathConfig, len(project.File.Paths))
		for i, path := range project.File.Paths {
			if path.Pattern == "" {
				return nil, fmt.Errorf("file project %q has a path without pattern", project.ID)
			}
			paths[i] = client.PathConfig{Pattern: path.Pattern, FileTypes: path.FileTypes, Name: path.Name}
		}
		return client.NewLocalFileClient(project.ID, paths)
	})
}
