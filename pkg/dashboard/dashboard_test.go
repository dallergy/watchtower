package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dallergy/watchtower/pkg/api"
	"github.com/dallergy/watchtower/pkg/registry/auth"
	"github.com/dallergy/watchtower/pkg/registry/credentials"
	"github.com/dallergy/watchtower/pkg/session"
	"github.com/dallergy/watchtower/pkg/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const token = "test-token"

type fixture struct {
	server   *httptest.Server
	store    *credentials.Store
	history  *History
	runs     []Target
	busy     bool
	verified []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := credentials.NewStore(filepath.Join(t.TempDir(), "registries.json"))
	require.NoError(t, err)

	f := &fixture{store: store, history: NewHistory()}
	d := New(Options{
		Config:      Config{Version: "v-test", Schedule: "@every 1h", Notifiers: []string{}},
		History:     f.history,
		Logs:        NewLogBuffer(10),
		Credentials: store,
		ListContainers: func() ([]ContainerInfo, error) {
			return []ContainerInfo{{ID: "abc", Name: "web", Image: "nginx:alpine", Watched: true}}, nil
		},
		StartRun: func(mode Mode, target Target) bool {
			if f.busy {
				return false
			}
			f.runs = append(f.runs, target)
			return true
		},
		VerifyCredentials: func(registry, username, password string) (auth.VerificationResult, error) {
			f.verified = append(f.verified, registry+"|"+username+"|"+password)
			if password == "bad" {
				return auth.VerificationResult{}, auth.ErrInvalidCredentials
			}
			return auth.VerificationResult{Verified: true, Message: "ok"}, nil
		},
	})

	a := api.New(token)
	d.Register(a)
	f.server = httptest.NewServer(a.Handler())
	t.Cleanup(f.server.Close)
	return f
}

func (f *fixture) do(t *testing.T, method, path, body string, authorized bool) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, f.server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	if authorized {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()

	var decoded map[string]any
	_ = json.NewDecoder(res.Body).Decode(&decoded)
	return res, decoded
}

func TestPageIsPublicButEndpointsNeedTheToken(t *testing.T) {
	f := newFixture(t)

	res, _ := f.do(t, "GET", "/", "", false)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Contains(t, res.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'")

	res, _ = f.do(t, "GET", "/assets/app.js", "", false)
	assert.Equal(t, http.StatusOK, res.StatusCode)

	for _, path := range []string{"/v1/status", "/v1/containers", "/v1/logs", "/v1/registries"} {
		res, _ = f.do(t, "GET", path, "", false)
		assert.Equal(t, http.StatusUnauthorized, res.StatusCode, path)
	}

	res, body := f.do(t, "GET", "/v1/status", "", true)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	assert.Equal(t, "v-test", body["config"].(map[string]any)["version"])
}

func TestStartRun(t *testing.T) {
	f := newFixture(t)

	res, _ := f.do(t, "POST", "/v1/runs", `{"mode":"check","containers":[" web ",""]}`, true)
	assert.Equal(t, http.StatusAccepted, res.StatusCode)
	require.Len(t, f.runs, 1)
	assert.Equal(t, []string{"web"}, f.runs[0].Containers)

	res, _ = f.do(t, "POST", "/v1/runs", `{"mode":"explode"}`, true)
	assert.Equal(t, http.StatusBadRequest, res.StatusCode)

	f.busy = true
	res, _ = f.do(t, "POST", "/v1/runs", `{}`, true)
	assert.Equal(t, http.StatusConflict, res.StatusCode)
}

func TestRegistryLogins(t *testing.T) {
	f := newFixture(t)

	// Rejected credentials are not saved
	res, _ := f.do(t, "POST", "/v1/registries", `{"registry":"docker.io","username":"alice","password":"bad"}`, true)
	assert.Equal(t, http.StatusUnprocessableEntity, res.StatusCode)
	assert.Empty(t, f.store.List())

	res, body := f.do(t, "POST", "/v1/registries", `{"registry":"docker.io","username":"alice","password":"good"}`, true)
	require.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "index.docker.io", body["registry"])
	_, hasPassword := body["password"]
	assert.False(t, hasPassword, "passwords must never be returned")

	res, body = f.do(t, "GET", "/v1/registries", "", true)
	require.Equal(t, http.StatusOK, res.StatusCode)
	assert.NotContains(t, mustJSON(t, body), "good")
	registries := body["registries"].([]any)
	require.Len(t, registries, 1)

	// Testing without a password uses the stored one
	res, _ = f.do(t, "POST", "/v1/registries/test", `{"registry":"index.docker.io"}`, true)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Equal(t, "index.docker.io|alice|good", f.verified[len(f.verified)-1])

	// Saving can skip the check
	res, _ = f.do(t, "POST", "/v1/registries", `{"registry":"ghcr.io","username":"bob","password":"bad","skipVerify":true}`, true)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Len(t, f.store.List(), 2)

	res, _ = f.do(t, "DELETE", "/v1/registries/ghcr.io", "", true)
	assert.Equal(t, http.StatusNoContent, res.StatusCode)
	res, _ = f.do(t, "DELETE", "/v1/registries/ghcr.io", "", true)
	assert.Equal(t, http.StatusNotFound, res.StatusCode)

	res, _ = f.do(t, "POST", "/v1/registries", `{"registry":"not a host","username":"x","password":"y"}`, true)
	assert.Equal(t, http.StatusBadRequest, res.StatusCode)
}

func TestRequestsMustBeJSON(t *testing.T) {
	f := newFixture(t)
	req, err := http.NewRequest("POST", f.server.URL+"/v1/runs", strings.NewReader("mode=check"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	_ = res.Body.Close()
	assert.Equal(t, http.StatusUnsupportedMediaType, res.StatusCode)
	assert.Empty(t, f.runs)
}

func TestContainersIncludeTheLastResult(t *testing.T) {
	f := newFixture(t)

	id := f.history.Start(TriggerSchedule, ModeCheck, Target{})
	progress := session.Progress{}
	progress.AddScanned(fakeContainer{}, types.ImageID("sha256:bbbbbbbbbbbbbbbb"))
	f.history.Finish(id, progress.Report(), nil)

	res, err := http.NewRequest("GET", f.server.URL+"/v1/containers", nil)
	require.NoError(t, err)
	res.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(res)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()

	var containers []ContainerInfo
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&containers))
	require.Len(t, containers, 1)
	require.NotNil(t, containers[0].LastResult)
	assert.Equal(t, "Stale", containers[0].LastResult.State)
	assert.Equal(t, ModeCheck, containers[0].LastResult.Mode)
}

func TestHistoryKeepsTheMostRecentRuns(t *testing.T) {
	h := NewHistory()
	for i := 0; i < maxRuns+5; i++ {
		h.Finish(h.Start(TriggerSchedule, ModeUpdate, Target{}), nil, nil)
	}
	runs := h.Runs()
	assert.Len(t, runs, maxRuns)
	assert.Equal(t, maxRuns+5, runs[0].ID, "the most recent run comes first")
	assert.Nil(t, h.Current())

	id := h.Start(TriggerDashboard, ModeCheck, Target{Containers: []string{"web"}})
	require.NotNil(t, h.Current())
	assert.Equal(t, id, h.Current().ID)

	assert.Nil(t, h.NextRun())
	next := time.Now().Add(time.Hour)
	h.SetNextRun(func() time.Time { return next })
	require.NotNil(t, h.NextRun())
	assert.Equal(t, next, *h.NextRun())
}

func TestLogBuffer(t *testing.T) {
	b := NewLogBuffer(3)
	for _, msg := range []string{"one", "two", "three", "four"} {
		require.NoError(t, b.Fire(logEntry(msg)))
	}
	entries := b.Since(0)
	require.Len(t, entries, 3)
	assert.Equal(t, "two", entries[0].Message)
	assert.Len(t, b.Since(entries[1].Seq), 1)
	assert.Empty(t, b.Since(entries[2].Seq))
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	require.NoError(t, err)
	return string(b)
}
