package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/dallergy/watchtower/pkg/registry/helpers"
	"github.com/dallergy/watchtower/pkg/types"
)

// ErrInvalidCredentials is returned when a registry rejects a username and password
var ErrInvalidCredentials = errors.New("the registry rejected the username or password")

// RateLimit is the Docker Hub pull rate limit of an account
type RateLimit struct {
	Limit     int    `json:"limit"`
	Remaining int    `json:"remaining"`
	Window    string `json:"window,omitempty"`
}

// VerificationResult describes the outcome of a successful credential check
type VerificationResult struct {
	// Verified is false when the registry accepted the request without asking for credentials,
	// in which case it is not known whether they are correct
	Verified  bool       `json:"verified"`
	Message   string     `json:"message"`
	RateLimit *RateLimit `json:"rateLimit,omitempty"`
}

// VerifyCredentials checks a username and password (or access token) against a registry, the same
// way docker login does: by following the authentication challenge of the registry's /v2/ endpoint.
func VerifyCredentials(registryHost, username, password string) (VerificationResult, error) {
	challengeURL := url.URL{Scheme: "https", Host: registryHost, Path: "/v2/"}
	req, err := GetChallengeRequest(challengeURL)
	if err != nil {
		return VerificationResult{}, err
	}

	res, err := helpers.HTTPClient().Do(req)
	if err != nil {
		return VerificationResult{}, fmt.Errorf("could not reach %s: %w", registryHost, err)
	}
	drain(res)

	basic := base64.StdEncoding.EncodeToString([]byte(username + ":" + password))

	if res.StatusCode == http.StatusOK {
		return VerificationResult{Verified: false, Message: "The registry allows anonymous access, so the credentials could not be checked"}, nil
	}

	scheme, params := parseChallenge(res.Header.Get(ChallengeHeader))
	switch scheme {
	case "basic":
		req, err = GetChallengeRequest(challengeURL)
		if err != nil {
			return VerificationResult{}, err
		}
		req.Header.Set("Authorization", "Basic "+basic)
		res, err = helpers.HTTPClient().Do(req)
		if err != nil {
			return VerificationResult{}, fmt.Errorf("could not reach %s: %w", registryHost, err)
		}
		drain(res)
		if err := statusError(res, registryHost); err != nil {
			return VerificationResult{}, err
		}
	case "bearer":
		if _, err := requestToken(params, "", basic); err != nil {
			return VerificationResult{}, err
		}
	default:
		return VerificationResult{}, fmt.Errorf("%s answered with %s and an unsupported authentication challenge", registryHost, res.Status)
	}

	result := VerificationResult{Verified: true, Message: "Logged in successfully"}
	if registryHost == helpers.DefaultRegistryHost {
		if limit, err := dockerHubRateLimit(basic); err == nil {
			result.RateLimit = limit
		}
	}
	return result, nil
}

// requestToken fetches a bearer token from the realm given in a challenge
func requestToken(params map[string]string, scope string, basic string) (string, error) {
	realm := params["realm"]
	if realm == "" {
		return "", errors.New("the registry's challenge did not include a realm to request a token from")
	}
	authURL, err := url.Parse(realm)
	if err != nil || authURL.Host == "" {
		return "", fmt.Errorf("the registry's challenge included an invalid realm %q", realm)
	}
	if basic != "" && authURL.Scheme != "https" {
		return "", fmt.Errorf("refusing to send registry credentials to the token service at %s, as it does not use HTTPS", authURL.Host)
	}

	query := authURL.Query()
	if service := params["service"]; service != "" {
		query.Set("service", service)
	}
	if scope != "" {
		query.Set("scope", scope)
	}
	authURL.RawQuery = query.Encode()

	req, err := http.NewRequest(http.MethodGet, authURL.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Watchtower (Docker)")
	if basic != "" {
		req.Header.Set("Authorization", "Basic "+basic)
	}

	res, err := helpers.HTTPClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach the token service at %s: %w", authURL.Host, err)
	}
	defer func() { _ = res.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxTokenResponseSize))
	if err != nil {
		return "", err
	}
	// Docker Hub answers 400 rather than 401 for user names it considers malformed
	if res.StatusCode == http.StatusBadRequest && basic != "" {
		return "", ErrInvalidCredentials
	}
	if err := statusError(res, authURL.Host); err != nil {
		return "", err
	}

	tokenResponse := &types.TokenResponse{}
	if err := json.Unmarshal(body, tokenResponse); err != nil {
		return "", fmt.Errorf("failed to parse the token response from %s: %w", authURL.Host, err)
	}
	token := tokenResponse.Token
	if token == "" {
		token = tokenResponse.AccessToken
	}
	if token == "" {
		return "", fmt.Errorf("the token response from %s did not include a token", authURL.Host)
	}
	return token, nil
}

// dockerHubRateLimit reads the pull rate limit of a Docker Hub account, using the image Docker
// provides for this purpose. A HEAD request does not count as a pull.
func dockerHubRateLimit(basic string) (*RateLimit, error) {
	const image = "ratelimitpreview/test"
	params := map[string]string{"realm": "https://auth.docker.io/token", "service": "registry.docker.io"}
	token, err := requestToken(params, "repository:"+image+":pull", basic)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodHead, "https://registry-1.docker.io/v2/"+image+"/manifests/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "Watchtower (Docker)")
	res, err := helpers.HTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	drain(res)

	limit, window := parseRateLimitHeader(res.Header.Get("RateLimit-Limit"))
	remaining, _ := parseRateLimitHeader(res.Header.Get("RateLimit-Remaining"))
	if limit < 0 || remaining < 0 {
		return nil, errors.New("docker hub did not report a rate limit")
	}
	return &RateLimit{Limit: limit, Remaining: remaining, Window: window}, nil
}

// parseRateLimitHeader parses values such as "100;w=21600" into the count and a readable window
func parseRateLimitHeader(value string) (int, string) {
	countValue, rest, _ := strings.Cut(value, ";")
	count, err := strconv.Atoi(strings.TrimSpace(countValue))
	if err != nil {
		return -1, ""
	}
	window := ""
	if _, seconds, found := strings.Cut(rest, "w="); found {
		if s, err := strconv.Atoi(strings.TrimSpace(seconds)); err == nil && s > 0 {
			if s%3600 == 0 {
				window = strconv.Itoa(s/3600) + "h"
			} else {
				window = strconv.Itoa(s) + "s"
			}
		}
	}
	return count, window
}

func statusError(res *http.Response, host string) error {
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return ErrInvalidCredentials
	case res.StatusCode >= 300:
		return fmt.Errorf("%s answered with %s", host, res.Status)
	}
	return nil
}

func drain(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxTokenResponseSize))
	_ = res.Body.Close()
}
