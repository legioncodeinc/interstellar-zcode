// Package packaging builds and verifies deterministic, user-local macOS app artifacts.
// It never signs, notarizes, installs, activates, or publishes an artifact.
package packaging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const (
	ManifestPath        = "Contents/Resources/build/bundle-manifest.json"
	ArchiveManifestName = "archive-manifest.json"
	ReleasePath         = "Contents/Resources/build/release.json"
	MetadataPath        = "Contents/Resources/build/build-metadata.json"
	maxManifestSize     = 2 << 20
	maxPackageFiles     = 1024
	maxPackageFileSize  = 512 << 20
)

var (
	versionPattern       = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	minimumSystemPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
)

// Release is the reviewed package identity and compatibility policy.
type Release struct {
	SchemaVersion        int      `json:"schemaVersion"`
	BundleIdentifier     string   `json:"bundleIdentifier"`
	BundleName           string   `json:"bundleName"`
	ExecutableName       string   `json:"executableName"`
	Version              string   `json:"version"`
	BuildNumber          int      `json:"buildNumber"`
	MinimumSystemVersion string   `json:"minimumSystemVersion"`
	Copyright            string   `json:"copyright"`
	Architectures        []string `json:"architectures"`
}

// Module identifies a module recorded in the package metadata. It is not an SBOM or license audit.
type Module struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// BuildMetadata records deterministic inputs without a timestamp or checkout path.
type BuildMetadata struct {
	SchemaVersion   int      `json:"schemaVersion"`
	GoVersion       string   `json:"goVersion"`
	Target          string   `json:"target"`
	Architectures   []string `json:"architectures"`
	BuildFlags      []string `json:"buildFlags"`
	Modules         []Module `json:"modules"`
	Reproducibility string   `json:"reproducibility"`
}

func loadRelease(source string) (Release, error) {
	var release Release
	if err := readStrictJSON(filepath.Join(source, "packaging", "release.json"), &release); err != nil {
		return release, err
	}
	if release.SchemaVersion != 1 || !versionPattern.MatchString(release.Version) ||
		!minimumSystemPattern.MatchString(release.MinimumSystemVersion) || release.BuildNumber < 1 ||
		release.BundleIdentifier != "inc.legion.interstellar.supervisor" ||
		release.BundleName != "Interstellar Supervisor" || release.ExecutableName != "interstellar-supervisor" ||
		release.Copyright == "" || len(release.Architectures) == 0 {
		return Release{}, fmt.Errorf("packaging: invalid release policy")
	}
	for _, arch := range release.Architectures {
		if arch != "arm64" && arch != "amd64" {
			return Release{}, fmt.Errorf("packaging: unsupported architecture policy")
		}
	}
	return release, nil
}

func readStrictJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("packaging: read metadata: %w", err)
	}
	if len(data) > maxManifestSize {
		return fmt.Errorf("packaging: metadata exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("packaging: invalid metadata: %w", err)
	}
	if decoder.More() {
		return fmt.Errorf("packaging: trailing metadata value")
	}
	return nil
}

func jsonBytes(value any) ([]byte, error) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func selectedArchitectures(request string) ([]string, error) {
	if request == "" || request == "current" {
		request = runtime.GOARCH
	}
	var architectures []string
	switch request {
	case "arm64", "amd64":
		architectures = []string{request}
	case "universal":
		architectures = []string{"arm64", "amd64"}
	default:
		return nil, fmt.Errorf("packaging: architecture must be current, arm64, amd64, or universal")
	}
	sort.Strings(architectures)
	return architectures, nil
}

func architectureLabel(architectures []string) string {
	if len(architectures) == 2 {
		return "universal"
	}
	return architectures[0]
}

func trimComment(line string) string {
	if index := strings.Index(line, "//"); index >= 0 {
		return line[:index]
	}
	return line
}
