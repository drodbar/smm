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

type Factory func(project config.Project) (client.Client, error)

// Validate rejects a config entry the provider cannot use, before any client
// is built. Nil accepts every entry.
type Validate func(project config.Project) error

// CallTimeout bounds every call made through a client built by New.
const CallTimeout = 30 * time.Second

type registration struct {
	factory  Factory
	validate Validate
}

var registry = map[string]registration{}

func Register(providerType string, factory Factory, validate Validate) {
	registry[providerType] = registration{factory: factory, validate: validate}
}

func New(project config.Project) (client.Client, error) {
	if project.ID == "" {
		return nil, errors.New("project entry without id")
	}
	registered, known := registry[project.Type]
	if !known {
		return nil, fmt.Errorf("unknown provider type %q for project %q", project.Type, project.ID)
	}
	if registered.validate != nil {
		if err := registered.validate(project); err != nil {
			return nil, err
		}
	}
	built, err := registered.factory(project)
	if err != nil {
		return nil, err
	}
	return client.Bounded(built, CallTimeout), nil
}
