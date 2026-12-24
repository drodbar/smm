package provider

import (
	"fmt"

	"smm/internal/client"
	"smm/internal/config"
)

func init() {
	Register(config.DefaultProjectType, func(project config.Project) (client.Client, error) {
		return client.NewGcp(project.GCPProject())
	}, nil)
	Register("aws", func(project config.Project) (client.Client, error) {
		return client.NewAws(project.AWS.Profile, project.AWS.Region)
	}, func(project config.Project) error {
		if project.AWS == nil {
			return fmt.Errorf("aws project %q needs an aws: block", project.ID)
		}
		return nil
	})
	Register("fake", func(project config.Project) (client.Client, error) {
		return client.NewFakeClient(project.ID)
	}, nil)
	Register("file", func(project config.Project) (client.Client, error) {
		paths := make([]client.PathConfig, len(project.File.Paths))
		for i, path := range project.File.Paths {
			paths[i] = client.PathConfig{Pattern: path.Pattern, FileTypes: path.FileTypes, Name: path.Name}
		}
		return client.NewLocalFileClient(project.ID, paths)
	}, func(project config.Project) error {
		if project.File == nil || len(project.File.Paths) == 0 {
			return fmt.Errorf("file project %q needs file.paths", project.ID)
		}
		for _, path := range project.File.Paths {
			if path.Pattern == "" {
				return fmt.Errorf("file project %q has a path without pattern", project.ID)
			}
		}
		return nil
	})
}
