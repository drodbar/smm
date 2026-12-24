package provider

import (
	"smm/internal/client"
	"smm/internal/config"
)

func init() {
	Register(config.DefaultProjectType, func(project config.Project) (client.Client, error) {
		return client.NewGcp(project.GCPProject())
	}, nil)
	Register("fake", func(project config.Project) (client.Client, error) {
		return client.NewFakeClient(project.ID)
	}, nil)
}
