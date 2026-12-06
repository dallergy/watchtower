package dashboard

import (
	"time"

	"github.com/dallergy/watchtower/pkg/types"
	dc "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	log "github.com/sirupsen/logrus"
)

func logEntry(msg string) *log.Entry {
	entry := log.NewEntry(log.StandardLogger())
	entry.Message = msg
	entry.Level = log.InfoLevel
	entry.Time = time.Now()
	return entry
}

// fakeContainer is the minimum needed to add a container to a session report
type fakeContainer struct{ types.Container }

func (fakeContainer) ID() types.ContainerID              { return "abc" }
func (fakeContainer) Name() string                       { return "/web" }
func (fakeContainer) ImageName() string                  { return "nginx:alpine" }
func (fakeContainer) SafeImageID() types.ImageID         { return "sha256:aaaaaaaaaaaaaaaa" }
func (fakeContainer) ImageID() types.ImageID             { return "sha256:aaaaaaaaaaaaaaaa" }
func (fakeContainer) ContainerInfo() *dc.InspectResponse { return &dc.InspectResponse{} }
func (fakeContainer) ImageInfo() *image.InspectResponse  { return &image.InspectResponse{} }
