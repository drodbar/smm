// Package provider is the single place that turns a configured project into a
// secrets client. Supporting a new provider means one Register call.
package provider

import (
	"errors"
	"fmt"
	"time"

	"smm/internal/client"
	"smm/internal/config"
)

// Factory rejects a config entry the provider cannot use before building
// anything for it.
type Factory func(project config.Project) (client.Client, error)

// CallTimeout bounds every call made through a client built by New.
const CallTimeout = 30 * time.Second

var registry = map[string]Factory{}

func Register(providerType string, factory Factory) {
	registry[providerType] = factory
}

func New(project config.Project) (client.Client, error) {
	if project.ID == "" {
		return nil, errors.New("project entry without id")
	}
	factory, known := registry[project.Type]
	if !known {
		return nil, fmt.Errorf("unknown provider type %q for project %q", project.Type, project.ID)
	}
	built, err := factory(project)
	if err != nil {
		return nil, err
	}
	return client.Bounded(built, CallTimeout), nil
}
