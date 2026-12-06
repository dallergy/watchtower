package credentials

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeRegistry(t *testing.T) {
	cases := map[string]string{
		"":                            "index.docker.io",
		"docker.io":                   "index.docker.io",
		"https://index.docker.io/v1/": "index.docker.io",
		"Registry-1.Docker.io":        "index.docker.io",
		"hub.docker.com":              "index.docker.io",
		"ghcr.io":                     "ghcr.io",
		"https://ghcr.io":             "ghcr.io",
		"ghcr.io/owner/image":         "ghcr.io",
		"registry.example.com:5000":   "registry.example.com:5000",
		"localhost:5000":              "localhost:5000",
		"10.0.0.2:5000":               "10.0.0.2:5000",
		"  quay.io  ":                 "quay.io",
	}
	for input, expected := range cases {
		got, err := NormalizeRegistry(input)
		require.NoError(t, err, input)
		assert.Equal(t, expected, got, input)
	}

	for _, invalid := range []string{"bad host", "-bad.example.com", "example.com:port", "exa_mple.com", "a..b"} {
		_, err := NormalizeRegistry(invalid)
		assert.Error(t, err, invalid)
	}
}

func TestStorePersistsCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "registries.json")

	store, err := NewStore(path)
	require.NoError(t, err)
	assert.Empty(t, store.List())

	_, err = store.Set("docker.io", "alice", "token-1")
	require.NoError(t, err)
	_, err = store.Set("ghcr.io", "bob", "token-2")
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	reloaded, err := NewStore(path)
	require.NoError(t, err)
	list := reloaded.List()
	require.Len(t, list, 2)
	assert.Equal(t, "ghcr.io", list[0].Registry)
	assert.Equal(t, "index.docker.io", list[1].Registry)
	assert.Equal(t, "alice", list[1].Username)

	cred, found := reloaded.Get("registry-1.docker.io")
	require.True(t, found)
	assert.Equal(t, "token-1", cred.Password)

	removed, err := reloaded.Delete("docker.io")
	require.NoError(t, err)
	assert.True(t, removed)
	removed, err = reloaded.Delete("docker.io")
	require.NoError(t, err)
	assert.False(t, removed)

	again, err := NewStore(path)
	require.NoError(t, err)
	assert.Len(t, again.List(), 1)
}

func TestStoreRejectsIncompleteCredentials(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "registries.json"))
	require.NoError(t, err)

	_, err = store.Set("ghcr.io", "", "token")
	assert.Error(t, err)
	_, err = store.Set("ghcr.io", "user", "")
	assert.Error(t, err)
	_, err = store.Set("not a host", "user", "token")
	assert.Error(t, err)
	assert.Empty(t, store.List())
}

func TestStoreWithoutPathCannotSave(t *testing.T) {
	store, err := NewStore("")
	require.NoError(t, err)

	_, err = store.Set("ghcr.io", "user", "token")
	assert.ErrorIs(t, err, ErrNoPath)
	_, found := store.Get("ghcr.io")
	assert.False(t, found, "a failed save must not leave the credential behind")
}

func TestStoreReportsUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "registries.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))

	_, err := NewStore(path)
	assert.Error(t, err)
}

func TestNilStoreGet(t *testing.T) {
	var store *Store
	_, found := store.Get("ghcr.io")
	assert.False(t, found)
}
