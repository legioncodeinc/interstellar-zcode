package packaging

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// BinaryBuilder produces one thin executable. Tests replace it with synthetic Mach-O fixtures.
type BinaryBuilder func(ctx context.Context, source, architecture, destination string) error

// BuildOptions selects a fresh destination and package architecture.
type BuildOptions struct {
	SourceDir    string
	OutDir       string
	Architecture string
	BuildBinary  BinaryBuilder
	GoVersion    string
}

// BuildResult names the generated local artifacts.
type BuildResult struct {
	AppPath             string   `json:"appPath"`
	ArchivePath         string   `json:"archivePath"`
	ArchiveManifestPath string   `json:"archiveManifestPath"`
	Architectures       []string `json:"architectures"`
}

// Build compiles the supervisor and writes a deterministic app, bundle manifest, ZIP, and archive manifest.
func Build(ctx context.Context, options BuildOptions) (BuildResult, error) {
	var result BuildResult
	if runtime.GOOS != "darwin" {
		return result, fmt.Errorf("packaging: macOS build host required")
	}
	if options.SourceDir == "" || options.OutDir == "" {
		return result, fmt.Errorf("packaging: source and output directories required")
	}
	source, err := filepath.Abs(options.SourceDir)
	if err != nil {
		return result, err
	}
	out, err := filepath.Abs(options.OutDir)
	if err != nil {
		return result, err
	}
	if err := freshDirectory(out); err != nil {
		return result, err
	}
	release, err := loadRelease(source)
	if err != nil {
		return result, err
	}
	architectures, err := selectedArchitectures(options.Architecture)
	if err != nil {
		return result, err
	}
	app := filepath.Join(out, release.BundleName+".app")
	contents := filepath.Join(app, "Contents")
	resources := filepath.Join(contents, "Resources")
	for _, directory := range []string{filepath.Join(contents, "MacOS"), resources, filepath.Join(resources, "build"), filepath.Join(resources, "licenses"), filepath.Join(resources, "tray")} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return result, fmt.Errorf("packaging: create bundle: %w", err)
		}
	}
	if options.BuildBinary == nil {
		options.BuildBinary = buildGoBinary
	}
	binary := filepath.Join(contents, "MacOS", release.ExecutableName)
	if err := buildExecutable(ctx, options, source, architectures, binary); err != nil {
		return result, err
	}
	observed, err := executableArchitectures(binary)
	if err != nil {
		return result, err
	}
	if !equalStrings(observed, architectures) {
		return result, fmt.Errorf("packaging: executable architecture mismatch")
	}
	if err := writePackageFiles(source, app, release, architectures, options.GoVersion); err != nil {
		return result, err
	}
	manifest, manifestData, err := writeBundleManifest(app)
	if err != nil {
		return result, err
	}
	archiveName := release.BundleName + "-" + release.Version + "-" + architectureLabel(architectures) + ".zip"
	archive := filepath.Join(out, archiveName)
	if err := writeDeterministicZIP(app, archive); err != nil {
		return result, err
	}
	archiveHash, err := fileSHA256(archive)
	if err != nil {
		return result, err
	}
	archiveManifest := ArchiveManifest{
		SchemaVersion: 1, DistributionFormat: "zip", Archive: archiveName,
		ArchiveSHA256: archiveHash, Bundle: release.BundleName + ".app",
		BundleManifest: ManifestPath, BundleManifestSHA256: manifest.Digest(manifestData),
		Version: release.Version, BuildNumber: release.BuildNumber, Architectures: architectures,
	}
	archiveManifestData, err := jsonBytes(archiveManifest)
	if err != nil {
		return result, err
	}
	archiveManifestPath := filepath.Join(out, ArchiveManifestName)
	if err := os.WriteFile(archiveManifestPath, archiveManifestData, 0o644); err != nil {
		return result, fmt.Errorf("packaging: write archive manifest: %w", err)
	}
	return BuildResult{AppPath: app, ArchivePath: archive, ArchiveManifestPath: archiveManifestPath, Architectures: architectures}, nil
}

func freshDirectory(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("packaging: output is not a real directory")
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return fmt.Errorf("packaging: inspect output: %w", err)
		}
		if len(entries) != 0 {
			return fmt.Errorf("packaging: output directory must be empty")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("packaging: inspect output: %w", err)
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return fmt.Errorf("packaging: create output: %w", err)
	}
	return nil
}

func buildExecutable(ctx context.Context, options BuildOptions, source string, architectures []string, destination string) error {
	if len(architectures) == 1 {
		return options.BuildBinary(ctx, source, architectures[0], destination)
	}
	temporary, err := os.MkdirTemp("", "supervisor-thin-binaries-")
	if err != nil {
		return fmt.Errorf("packaging: temporary build: %w", err)
	}
	defer os.RemoveAll(temporary)
	thin := make([]string, 0, len(architectures))
	for _, architecture := range architectures {
		path := filepath.Join(temporary, architecture)
		if err := options.BuildBinary(ctx, source, architecture, path); err != nil {
			return err
		}
		thin = append(thin, path)
	}
	arguments := []string{"lipo", "-create"}
	arguments = append(arguments, thin...)
	arguments = append(arguments, "-output", destination)
	if output, err := exec.CommandContext(ctx, "xcrun", arguments...).CombinedOutput(); err != nil {
		return fmt.Errorf("packaging: lipo failed: %w: %s", err, boundedText(output))
	}
	return os.Chmod(destination, 0o755)
}

func buildGoBinary(ctx context.Context, source, architecture, destination string) error {
	arguments := []string{"-C", source, "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid=", "-o", destination, "./cmd/supervisor"}
	command := exec.CommandContext(ctx, "go", arguments...)
	command.Env = append(os.Environ(), "GOOS=darwin", "GOARCH="+architecture, "CGO_ENABLED=1", "GOPROXY=off", "GOTOOLCHAIN=local", "SOURCE_DATE_EPOCH=0", "ZERO_AR_DATE=1", "LC_ALL=C")
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("packaging: go build %s failed: %w: %s", architecture, err, boundedText(output))
	}
	return os.Chmod(destination, 0o755)
}

func writePackageFiles(source, app string, release Release, architectures []string, goVersion string) error {
	info, err := infoPlist(release)
	if err != nil {
		return err
	}
	if goVersion == "" {
		goVersion = runtime.Version()
	}
	modules, err := moduleInventory(filepath.Join(source, "go.mod"))
	if err != nil {
		return err
	}
	metadata := BuildMetadata{SchemaVersion: 1, GoVersion: goVersion, Target: "darwin", Architectures: architectures,
		BuildFlags: []string{"-mod=readonly", "-trimpath", "-buildvcs=false", "-ldflags=-s -w -buildid="},
		Modules:    modules, Reproducibility: "same source, dependency graph, Go toolchain, cgo toolchain, target, and flags"}
	metadataData, err := jsonBytes(metadata)
	if err != nil {
		return err
	}
	releaseData, err := jsonBytes(release)
	if err != nil {
		return err
	}
	files := []struct {
		source, destination string
		data                []byte
	}{
		{destination: filepath.Join(app, "Contents", "Info.plist"), data: info},
		{source: filepath.Join(source, "internal", "tray", "assets", "Interstellar.icns"), destination: filepath.Join(app, "Contents", "Resources", "Interstellar.icns")},
		{destination: filepath.Join(app, "Contents", "PkgInfo"), data: []byte("APPL????")},
		{destination: filepath.Join(app, ReleasePath), data: releaseData},
		{destination: filepath.Join(app, MetadataPath), data: metadataData},
	}
	for _, name := range []string{"LICENSE.txt", "THIRD_PARTY_NOTICES.txt", "LICENSE-APACHE-2.0.txt"} {
		files = append(files, struct {
			source, destination string
			data                []byte
		}{source: filepath.Join(source, "packaging", name), destination: filepath.Join(app, "Contents", "Resources", "licenses", name)})
	}
	for _, name := range []string{"starting.png", "healthy.png", "degraded.png", "paused.png", "offline.png"} {
		files = append(files, struct {
			source, destination string
			data                []byte
		}{source: filepath.Join(source, "internal", "tray", "assets", name), destination: filepath.Join(app, "Contents", "Resources", "tray", name)})
	}
	for _, file := range files {
		data := file.data
		if file.source != "" {
			info, err := os.Lstat(file.source)
			if err != nil || !info.Mode().IsRegular() || info.Size() > maxPackageFileSize {
				return fmt.Errorf("packaging: unsafe or missing package input %s", filepath.Base(file.source))
			}
			data, err = os.ReadFile(file.source)
			if err != nil {
				return fmt.Errorf("packaging: read package input: %w", err)
			}
		}
		if err := os.WriteFile(file.destination, data, 0o644); err != nil {
			return fmt.Errorf("packaging: write package input: %w", err)
		}
	}
	return nil
}

func infoPlist(release Release) ([]byte, error) {
	// A fixed XML template avoids platform-specific plist serialization and timestamps.
	escape := func(value string) string {
		var buffer bytes.Buffer
		if err := xml.EscapeText(&buffer, []byte(value)); err != nil {
			panic(err)
		}
		return buffer.String()
	}
	entries := []struct{ key, value string }{
		{"CFBundleDevelopmentRegion", "en"}, {"CFBundleExecutable", release.ExecutableName},
		{"CFBundleIconFile", "Interstellar.icns"},
		{"CFBundleIdentifier", release.BundleIdentifier}, {"CFBundleInfoDictionaryVersion", "6.0"},
		{"CFBundleName", release.BundleName}, {"CFBundleDisplayName", release.BundleName},
		{"CFBundlePackageType", "APPL"}, {"CFBundleShortVersionString", release.Version},
		{"CFBundleVersion", strconv.Itoa(release.BuildNumber)}, {"LSMinimumSystemVersion", release.MinimumSystemVersion},
		{"NSHumanReadableCopyright", release.Copyright},
	}
	var body strings.Builder
	body.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\">\n<dict>\n")
	for _, entry := range entries {
		fmt.Fprintf(&body, "  <key>%s</key>\n  <string>%s</string>\n", entry.key, escape(entry.value))
	}
	body.WriteString("  <key>LSUIElement</key>\n  <true/>\n  <key>NSHighResolutionCapable</key>\n  <true/>\n</dict>\n</plist>\n")
	return []byte(body.String()), nil
}

func moduleInventory(path string) ([]Module, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("packaging: read go.mod: %w", err)
	}
	defer file.Close()
	modules := []Module{}
	inside := false
	scanner := bufio.NewScanner(io.LimitReader(file, 1<<20))
	for scanner.Scan() {
		line := strings.TrimSpace(trimComment(scanner.Text()))
		if line == "require (" {
			inside = true
			continue
		}
		if inside && line == ")" {
			inside = false
			continue
		}
		if inside {
			line = "require " + line
		}
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "require" {
			modules = append(modules, Module{Path: fields[1], Version: fields[2]})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("packaging: scan go.mod: %w", err)
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Path < modules[j].Path })
	return modules, nil
}

func boundedText(data []byte) string {
	const limit = 4096
	if len(data) > limit {
		data = data[:limit]
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, string(data))
}
