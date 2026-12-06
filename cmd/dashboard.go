package cmd

import (
	"os"
	"strings"

	"github.com/dallergy/watchtower/internal/meta"
	"github.com/dallergy/watchtower/pkg/dashboard"
	"github.com/dallergy/watchtower/pkg/filters"
	"github.com/dallergy/watchtower/pkg/metrics"
	"github.com/dallergy/watchtower/pkg/registry"
	t "github.com/dallergy/watchtower/pkg/types"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

// logBufferSize is how many log entries the dashboard keeps
const logBufferSize = 500

// newDashboard creates the web dashboard, wired to the update lock shared with the scheduler
// and the update API, so that only one run happens at a time.
func newDashboard(c *cobra.Command, filter t.Filter, filterDesc string, updateLock chan bool) *dashboard.Dashboard {
	f := c.PersistentFlags()
	scheduleSpec, _ := f.GetString("schedule")
	enableUpdateAPI, _ := f.GetBool("http-api-update")
	periodicPolls, _ := f.GetBool("http-api-periodic-polls")
	enableMetricsAPI, _ := f.GetBool("http-api-metrics")
	includeStopped, _ := f.GetBool("include-stopped")
	reviveStopped, _ := f.GetBool("revive-stopped")
	apiVersion, _ := f.GetString("api-version")

	logs := dashboard.NewLogBuffer(logBufferSize)
	log.AddHook(logs)

	config := dashboard.Config{
		Version:          meta.Version,
		Schedule:         scheduleSpec,
		PeriodicRuns:     !enableUpdateAPI || periodicPolls,
		Filter:           filterDesc,
		Notifiers:        notifier.GetNames(),
		Cleanup:          cleanup,
		MonitorOnly:      monitorOnly,
		NoRestart:        noRestart,
		NoPull:           noPull,
		IncludeStopped:   includeStopped,
		ReviveStopped:    reviveStopped,
		RollingRestart:   rollingRestart,
		LifecycleHooks:   lifecycleHooks,
		LabelEnable:      enableLabel,
		LabelPrecedence:  labelPrecedence,
		Scope:            scope,
		StopTimeout:      timeout.String(),
		UpdateAPI:        enableUpdateAPI,
		MetricsAPI:       enableMetricsAPI,
		CredentialsFile:  credentialStore.Path(),
		DockerHost:       os.Getenv("DOCKER_HOST"),
		DockerAPIVersion: apiVersion,
	}
	if config.Notifiers == nil {
		config.Notifiers = []string{}
	}

	return dashboard.New(dashboard.Options{
		Config:      config,
		History:     runHistory,
		Logs:        logs,
		Credentials: credentialStore,
		ListContainers: func() ([]dashboard.ContainerInfo, error) {
			return listDashboardContainers(filter)
		},
		StartRun: func(mode dashboard.Mode, target dashboard.Target) bool {
			select {
			case v := <-updateLock:
				go func() {
					defer func() { updateLock <- v }()
					runFilter := filter
					if len(target.Images) > 0 {
						runFilter = filters.FilterByImage(target.Images, runFilter)
					}
					if len(target.Containers) > 0 {
						runFilter = filters.FilterByContainerNames(target.Containers, runFilter)
					}
					log.Infof("A %s was started from the dashboard", runName(mode))
					metric := runUpdatesWithNotifications(runFilter, dashboard.TriggerDashboard, mode, target)
					metrics.RegisterScan(metric)
				}()
				return true
			default:
				return false
			}
		},
		OtherCredentials: func() dashboard.OtherCredentials {
			path, registries, credsStore := registry.ConfigAuthSummary()
			return dashboard.OtherCredentials{
				EnvUsername:      registry.EnvAuthUsername(),
				ConfigFile:       path,
				ConfigRegistries: registries,
				CredentialsStore: credsStore,
			}
		},
	})
}

func runName(mode dashboard.Mode) string {
	if mode == dashboard.ModeCheck {
		return "check for updates"
	}
	return "update"
}

// listDashboardContainers lists the containers Watchtower can see, and marks those it watches
func listDashboardContainers(filter t.Filter) ([]dashboard.ContainerInfo, error) {
	containers, err := client.ListContainers(filters.NoFilter)
	if err != nil {
		return nil, err
	}

	params := newUpdateParams(filter)
	list := make([]dashboard.ContainerInfo, 0, len(containers))
	for _, c := range containers {
		info := dashboard.ContainerInfo{
			ID:           string(c.ID()),
			Name:         strings.TrimPrefix(c.Name(), "/"),
			Image:        c.ImageName(),
			ImageID:      c.SafeImageID().ShortID(),
			Watched:      filter(c),
			MonitorOnly:  c.IsMonitorOnly(params),
			NoPull:       c.IsNoPull(params),
			IsWatchtower: c.IsWatchtower(),
		}
		if details := c.ContainerInfo(); details != nil {
			info.Created = details.Created
			if details.State != nil {
				info.State = string(details.State.Status)
			}
		}
		list = append(list, info)
	}
	return list, nil
}
