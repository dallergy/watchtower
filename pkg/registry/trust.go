package registry

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"sort"

	stored "github.com/dallergy/watchtower/pkg/registry/credentials"
	"github.com/dallergy/watchtower/pkg/registry/helpers"
	cliconfig "github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/config/configfile"
	"github.com/docker/cli/cli/config/credentials"
	"github.com/docker/cli/cli/config/types"
	log "github.com/sirupsen/logrus"
)

// credentialStore holds the registry logins added at runtime, e.g. through the dashboard
var credentialStore *stored.Store

// SetCredentialStore sets the store with registry logins that take precedence over other credentials
func SetCredentialStore(store *stored.Store) {
	credentialStore = store
}

// EncodedAuth returns an encoded auth config for the given registry
// loaded from the stored registry logins, environment variables or docker config
// as available in that order
func EncodedAuth(ref string) (string, error) {
	if auth, found, err := EncodedStoreAuth(ref); found || err != nil {
		return auth, err
	}
	auth, err := EncodedEnvAuth()
	if err != nil {
		auth, err = EncodedConfigAuth(ref)
	}
	return auth, err
}

// EncodedStoreAuth returns an encoded auth config for the registry of the given image,
// if a login for it has been stored (for example through the dashboard)
func EncodedStoreAuth(imageRef string) (string, bool, error) {
	if credentialStore == nil {
		return "", false, nil
	}
	server, err := helpers.GetRegistryAddress(imageRef)
	if err != nil {
		return "", false, nil
	}
	cred, found := credentialStore.Get(server)
	if !found {
		return "", false, nil
	}
	log.Debugf("Loaded stored auth credentials for user %s, on registry %s", cred.Username, server)
	auth, err := EncodeAuth(types.AuthConfig{Username: cred.Username, Password: cred.Password})
	return auth, true, err
}

// EncodedEnvAuth returns an encoded auth config for the given registry
// loaded from environment variables
// Returns an error if authentication environment variables have not been set
func EncodedEnvAuth() (string, error) {
	username := os.Getenv("REPO_USER")
	password := os.Getenv("REPO_PASS")
	if username != "" && password != "" {
		auth := types.AuthConfig{
			Username: username,
			Password: password,
		}

		log.Debugf("Loaded auth credentials for registry user %s from environment", auth.Username)
		// CREDENTIAL: Uncomment to log REPO_PASS environment variable
		// log.Tracef("Using auth password %s", auth.Password)

		return EncodeAuth(auth)
	}
	return "", errors.New("registry auth environment variables (REPO_USER, REPO_PASS) not set")
}

// EncodedConfigAuth returns an encoded auth config for the given registry
// loaded from the docker config
// Returns an empty string if credentials cannot be found for the referenced server
// The docker config must be mounted on the container
func EncodedConfigAuth(imageRef string) (string, error) {
	server, err := helpers.GetRegistryAddress(imageRef)
	if err != nil {
		log.Errorf("Could not get registry from image ref %s", imageRef)
		return "", err
	}

	configDir := os.Getenv("DOCKER_CONFIG")
	if configDir == "" {
		configDir = "/"
	}
	configFile, err := cliconfig.Load(configDir)
	if err != nil {
		log.Errorf("Unable to find default config file: %s", err)
		return "", err
	}
	credStore := CredentialsStore(*configFile)
	auth, _ := credStore.Get(server) // returns (types.AuthConfig{}) if server not in credStore

	if auth == (types.AuthConfig{}) {
		log.WithField("config_file", configFile.Filename).Debugf("No credentials for %s found", server)
		return "", nil
	}
	log.Debugf("Loaded auth credentials for user %s, on registry %s, from file %s", auth.Username, server, configFile.Filename)
	// CREDENTIAL: Uncomment to log docker config password
	// log.Tracef("Using auth password %s", auth.Password)
	return EncodeAuth(auth)
}

// CredentialsStore returns a new credentials store based
// on the settings provided in the configuration file.
func CredentialsStore(configFile configfile.ConfigFile) credentials.Store {
	if configFile.CredentialsStore != "" {
		return credentials.NewNativeStore(&configFile, configFile.CredentialsStore)
	}
	return credentials.NewFileStore(&configFile)
}

// EncodeAuth Base64 encode an AuthConfig struct for transmission over HTTP
func EncodeAuth(authConfig types.AuthConfig) (string, error) {
	buf, err := json.Marshal(authConfig)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(buf), nil
}

// ConfigAuthSummary lists the registries that have credentials in the docker config file,
// along with the path of that file and the credential helper it uses, if any.
// No credentials are returned.
func ConfigAuthSummary() (path string, registries []string, credsStore string) {
	configDir := os.Getenv("DOCKER_CONFIG")
	if configDir == "" {
		configDir = "/"
	}
	configFile, err := cliconfig.Load(configDir)
	if err != nil || configFile == nil {
		return "", nil, ""
	}
	if _, err := os.Stat(configFile.Filename); err != nil {
		return "", nil, ""
	}
	for server := range configFile.AuthConfigs {
		registries = append(registries, server)
	}
	for server := range configFile.CredentialHelpers {
		registries = append(registries, server)
	}
	sort.Strings(registries)
	return configFile.Filename, registries, configFile.CredentialsStore
}

// EnvAuthUsername returns the user set with REPO_USER, if REPO_USER and REPO_PASS are both set
func EnvAuthUsername() string {
	if os.Getenv("REPO_USER") != "" && os.Getenv("REPO_PASS") != "" {
		return os.Getenv("REPO_USER")
	}
	return ""
}
