package registry

import (
	"encoding/base64"
	"os"
	"path/filepath"

	"github.com/dallergy/watchtower/pkg/registry/credentials"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Registry credential helpers", func() {
	Describe("EncodedAuth", func() {
		It("should return repo credentials from env when set", func() {
			var err error
			expected := "eyJ1c2VybmFtZSI6ImNvbnRhaW5ycnItdXNlciIsInBhc3N3b3JkIjoiY29udGFpbnJyci1wYXNzIn0="

			err = os.Setenv("REPO_USER", "containrrr-user")
			Expect(err).NotTo(HaveOccurred())

			err = os.Setenv("REPO_PASS", "containrrr-pass")
			Expect(err).NotTo(HaveOccurred())

			config, err := EncodedEnvAuth()
			Expect(config).To(Equal(expected))
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Describe("EncodedEnvAuth", func() {
		It("should return an error if repo envs are unset", func() {
			_ = os.Unsetenv("REPO_USER")
			_ = os.Unsetenv("REPO_PASS")

			_, err := EncodedEnvAuth()
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("EncodedConfigAuth", func() {
		It("should return an error if file is not present", func() {
			var err error

			err = os.Setenv("DOCKER_CONFIG", "/dev/null/should-fail")
			Expect(err).NotTo(HaveOccurred())

			_, err = EncodedConfigAuth("")
			Expect(err).To(HaveOccurred())
		})
	})
})

var _ = Describe("Stored registry logins", func() {
	AfterEach(func() {
		SetCredentialStore(nil)
		_ = os.Unsetenv("REPO_USER")
		_ = os.Unsetenv("REPO_PASS")
	})

	It("should take precedence over the environment for their registry", func() {
		store, err := credentials.NewStore(filepath.Join(GinkgoT().TempDir(), "registries.json"))
		Expect(err).NotTo(HaveOccurred())
		_, err = store.Set("ghcr.io", "stored-user", "stored-pass")
		Expect(err).NotTo(HaveOccurred())
		SetCredentialStore(store)

		Expect(os.Setenv("REPO_USER", "env-user")).To(Succeed())
		Expect(os.Setenv("REPO_PASS", "env-pass")).To(Succeed())

		auth, err := EncodedAuth("ghcr.io/owner/image:latest")
		Expect(err).NotTo(HaveOccurred())
		decoded, err := base64.URLEncoding.DecodeString(auth)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(decoded)).To(ContainSubstring(`"username":"stored-user"`))

		// Other registries still use the environment
		auth, err = EncodedAuth("quay.io/owner/image:latest")
		Expect(err).NotTo(HaveOccurred())
		decoded, err = base64.URLEncoding.DecodeString(auth)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(decoded)).To(ContainSubstring(`"username":"env-user"`))
	})

	It("should match Docker Hub images without a registry in their name", func() {
		store, err := credentials.NewStore(filepath.Join(GinkgoT().TempDir(), "registries.json"))
		Expect(err).NotTo(HaveOccurred())
		_, err = store.Set("docker.io", "hub-user", "hub-pass")
		Expect(err).NotTo(HaveOccurred())
		SetCredentialStore(store)

		auth, found, err := EncodedStoreAuth("nginx:alpine")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		decoded, err := base64.URLEncoding.DecodeString(auth)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(decoded)).To(ContainSubstring(`"username":"hub-user"`))
	})
})
