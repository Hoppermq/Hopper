package common

import (
	"github.com/google/uuid"
	"github.com/hoppermq/hopper/pkg/domain"
	serviceloader "github.com/zixyos/goloader/service"
)

// GenerateIdentifier generates a new unique identifier using UUID.
func GenerateIdentifier() domain.ID {
	return domain.ID(uuid.NewString())
}

// ServiceIDGenerator returns a new random identifier in the shape the service
// loader expects. It is passed to serviceloader.WithGenerator.
func ServiceIDGenerator() serviceloader.UUID {
	return serviceloader.UUID(uuid.New())
}
