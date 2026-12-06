package dashboard

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dallergy/watchtower/pkg/api"
	"github.com/dallergy/watchtower/pkg/registry/auth"
	"github.com/dallergy/watchtower/pkg/registry/credentials"
	log "github.com/sirupsen/logrus"
)

//go:embed static
var staticFiles embed.FS

// maxBodySize limits how much of a request body is read
const maxBodySize = 64 * 1024

// Config is the configuration of this Watchtower instance, as shown in the dashboard
type Config struct {
	Version          string   `json:"version"`
	Schedule         string   `json:"schedule"`
	PeriodicRuns     bool     `json:"periodicRuns"`
	Filter           string   `json:"filter"`
	Notifiers        []string `json:"notifiers"`
	Cleanup          bool     `json:"cleanup"`
	MonitorOnly      bool     `json:"monitorOnly"`
	NoRestart        bool     `json:"noRestart"`
	NoPull           bool     `json:"noPull"`
	IncludeStopped   bool     `json:"includeStopped"`
	ReviveStopped    bool     `json:"reviveStopped"`
	RollingRestart   bool     `json:"rollingRestart"`
	LifecycleHooks   bool     `json:"lifecycleHooks"`
	LabelEnable      bool     `json:"labelEnable"`
	LabelPrecedence  bool     `json:"labelPrecedence"`
	Scope            string   `json:"scope"`
	StopTimeout      string   `json:"stopTimeout"`
	UpdateAPI        bool     `json:"updateApi"`
	MetricsAPI       bool     `json:"metricsApi"`
	CredentialsFile  string   `json:"credentialsFile"`
	DockerHost       string   `json:"dockerHost"`
	DockerAPIVersion string   `json:"dockerApiVersion,omitempty"`
}

// ContainerInfo describes a container as listed in the dashboard
type ContainerInfo struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	Image        string      `json:"image"`
	ImageID      string      `json:"imageId"`
	State        string      `json:"state"`
	Created      string      `json:"created,omitempty"`
	Watched      bool        `json:"watched"`
	MonitorOnly  bool        `json:"monitorOnly"`
	NoPull       bool        `json:"noPull"`
	IsWatchtower bool        `json:"isWatchtower"`
	LastResult   *LastResult `json:"lastResult,omitempty"`
}

// OtherCredentials describes credentials configured outside of the dashboard
type OtherCredentials struct {
	// EnvUsername is the user set with REPO_USER, if REPO_USER and REPO_PASS are both set
	EnvUsername string `json:"envUsername,omitempty"`
	// ConfigFile is the docker config file that is read for credentials
	ConfigFile string `json:"configFile,omitempty"`
	// ConfigRegistries are the registries that have credentials in the docker config file
	ConfigRegistries []string `json:"configRegistries"`
	// CredentialsStore is the credential helper used by the docker config file, if any
	CredentialsStore string `json:"credentialsStore,omitempty"`
}

// Options configure the dashboard
type Options struct {
	Config      Config
	History     *History
	Logs        *LogBuffer
	Credentials *credentials.Store
	// ListContainers lists the containers Watchtower can see
	ListContainers func() ([]ContainerInfo, error)
	// StartRun starts a run in the background. It returns false if another run is in progress.
	StartRun func(mode Mode, target Target) bool
	// OtherCredentials describes the credentials configured outside of the dashboard
	OtherCredentials func() OtherCredentials
	// VerifyCredentials checks a login against a registry; it defaults to auth.VerifyCredentials
	VerifyCredentials func(registry, username, password string) (auth.VerificationResult, error)
}

// Dashboard serves the web dashboard and its endpoints
type Dashboard struct {
	opts Options
}

// New creates a dashboard
func New(opts Options) *Dashboard {
	if opts.History == nil {
		opts.History = NewHistory()
	}
	if opts.Logs == nil {
		opts.Logs = NewLogBuffer(1)
	}
	if opts.VerifyCredentials == nil {
		opts.VerifyCredentials = auth.VerifyCredentials
	}
	if opts.OtherCredentials == nil {
		opts.OtherCredentials = func() OtherCredentials { return OtherCredentials{} }
	}
	return &Dashboard{opts: opts}
}

// Register adds the dashboard and its endpoints to the API server.
// The endpoints require the API token; the static files of the page do not.
func (d *Dashboard) Register(a *api.API) {
	static, _ := fs.Sub(staticFiles, "static")
	files := http.FileServerFS(static)

	a.RegisterPublic("GET /{$}", withPageHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, static, "index.html")
	})))
	a.RegisterPublic("GET /assets/", withPageHeaders(files))

	a.RegisterFunc("GET /v1/status", d.handleStatus)
	a.RegisterFunc("GET /v1/containers", d.handleContainers)
	a.RegisterFunc("POST /v1/runs", d.handleStartRun)
	a.RegisterFunc("GET /v1/logs", d.handleLogs)
	a.RegisterFunc("GET /v1/registries", d.handleListRegistries)
	a.RegisterFunc("POST /v1/registries", d.handleSaveRegistry)
	a.RegisterFunc("POST /v1/registries/test", d.handleTestRegistry)
	a.RegisterFunc("DELETE /v1/registries/{registry}", d.handleDeleteRegistry)
}

// withPageHeaders adds headers that keep the page from being framed or loading anything
// from elsewhere
func withPageHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

type statusResponse struct {
	Config  Config     `json:"config"`
	Current *Run       `json:"current"`
	NextRun *time.Time `json:"nextRun"`
	Runs    []Run      `json:"runs"`
	Now     time.Time  `json:"now"`
}

func (d *Dashboard) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{
		Config:  d.opts.Config,
		Current: d.opts.History.Current(),
		NextRun: d.opts.History.NextRun(),
		Runs:    d.opts.History.Runs(),
		Now:     time.Now(),
	})
}

func (d *Dashboard) handleContainers(w http.ResponseWriter, _ *http.Request) {
	if d.opts.ListContainers == nil {
		writeJSON(w, http.StatusOK, []ContainerInfo{})
		return
	}
	containers, err := d.opts.ListContainers()
	if err != nil {
		log.WithError(err).Debug("Failed to list containers for the dashboard")
		writeError(w, http.StatusBadGateway, "Failed to list containers: "+err.Error())
		return
	}

	results := d.opts.History.LastResults()
	for i := range containers {
		if result, found := results[containers[i].Name]; found {
			containers[i].LastResult = &result
		}
	}
	writeJSON(w, http.StatusOK, containers)
}

type startRunRequest struct {
	Mode       Mode     `json:"mode"`
	Images     []string `json:"images"`
	Containers []string `json:"containers"`
}

func (d *Dashboard) handleStartRun(w http.ResponseWriter, r *http.Request) {
	var req startRunRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Mode == "" {
		req.Mode = ModeUpdate
	}
	if req.Mode != ModeUpdate && req.Mode != ModeCheck {
		writeError(w, http.StatusBadRequest, `mode must be "update" or "check"`)
		return
	}

	target := Target{Images: trimAll(req.Images), Containers: trimAll(req.Containers)}
	if d.opts.StartRun == nil || !d.opts.StartRun(req.Mode, target) {
		writeError(w, http.StatusConflict, "Another run is already in progress")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

func (d *Dashboard) handleLogs(w http.ResponseWriter, r *http.Request) {
	var since uint64
	if value := r.URL.Query().Get("since"); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be a number")
			return
		}
		since = parsed
	}
	writeJSON(w, http.StatusOK, d.opts.Logs.Since(since))
}

type registriesResponse struct {
	Registries []credentials.Summary `json:"registries"`
	Writable   bool                  `json:"writable"`
	File       string                `json:"file"`
	Other      OtherCredentials      `json:"other"`
}

func (d *Dashboard) handleListRegistries(w http.ResponseWriter, _ *http.Request) {
	resp := registriesResponse{Registries: []credentials.Summary{}, Other: d.opts.OtherCredentials()}
	if resp.Other.ConfigRegistries == nil {
		resp.Other.ConfigRegistries = []string{}
	}
	if store := d.opts.Credentials; store != nil {
		resp.Registries = store.List()
		resp.File = store.Path()
		resp.Writable = store.Path() != ""
	}
	writeJSON(w, http.StatusOK, resp)
}

type registryRequest struct {
	Registry string `json:"registry"`
	Username string `json:"username"`
	Password string `json:"password"`
	// SkipVerify saves the credentials without checking them against the registry first
	SkipVerify bool `json:"skipVerify"`
}

type registryResponse struct {
	credentials.Summary
	Verification *auth.VerificationResult `json:"verification,omitempty"`
}

// resolve normalizes the registry of a request, and fills in a stored password if none was given
func (d *Dashboard) resolve(w http.ResponseWriter, req *registryRequest) bool {
	host, err := credentials.NormalizeRegistry(req.Registry)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return false
	}
	req.Registry = host
	req.Username = strings.TrimSpace(req.Username)

	if req.Password == "" && d.opts.Credentials != nil {
		if stored, found := d.opts.Credentials.Get(host); found && (req.Username == "" || req.Username == stored.Username) {
			req.Username = stored.Username
			req.Password = stored.Password
		}
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "A username and a password or access token are required")
		return false
	}
	return true
}

func (d *Dashboard) verify(w http.ResponseWriter, req registryRequest) (*auth.VerificationResult, bool) {
	result, err := d.opts.VerifyCredentials(req.Registry, req.Username, req.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		writeError(w, http.StatusUnprocessableEntity, "Login failed: "+err.Error())
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "Could not check the login: "+err.Error())
		return nil, false
	}
	return &result, true
}

func (d *Dashboard) handleTestRegistry(w http.ResponseWriter, r *http.Request) {
	var req registryRequest
	if !readJSON(w, r, &req) || !d.resolve(w, &req) {
		return
	}
	result, ok := d.verify(w, req)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, registryResponse{
		Summary:      credentials.Summary{Registry: req.Registry, Username: req.Username},
		Verification: result,
	})
}

func (d *Dashboard) handleSaveRegistry(w http.ResponseWriter, r *http.Request) {
	store := d.opts.Credentials
	if store == nil || store.Path() == "" {
		writeError(w, http.StatusConflict, "Saving registry logins is disabled, as no credentials file has been configured")
		return
	}

	var req registryRequest
	if !readJSON(w, r, &req) || !d.resolve(w, &req) {
		return
	}

	var result *auth.VerificationResult
	if !req.SkipVerify {
		var ok bool
		if result, ok = d.verify(w, req); !ok {
			return
		}
	}

	cred, err := store.Set(req.Registry, req.Username, req.Password)
	if err != nil {
		log.WithError(err).Error("Failed to save registry login")
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	log.WithField("registry", cred.Registry).Infof("Saved the registry login for %s", cred.Username)
	writeJSON(w, http.StatusOK, registryResponse{
		Summary:      credentials.Summary{Registry: cred.Registry, Username: cred.Username, UpdatedAt: cred.UpdatedAt},
		Verification: result,
	})
}

func (d *Dashboard) handleDeleteRegistry(w http.ResponseWriter, r *http.Request) {
	store := d.opts.Credentials
	if store == nil {
		writeError(w, http.StatusNotFound, "No login is stored for this registry")
		return
	}
	removed, err := store.Delete(r.PathValue("registry"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "No login is stored for this registry")
		return
	}
	log.WithField("registry", r.PathValue("registry")).Info("Removed the registry login")
	w.WriteHeader(http.StatusNoContent)
}

func trimAll(values []string) []string {
	var out []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func readJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if contentType := r.Header.Get("Content-Type"); contentType != "" && !strings.HasPrefix(contentType, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Send the request body as JSON, with the header Content-Type: application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodySize))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "Invalid request body: "+err.Error())
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
