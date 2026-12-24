package nativeprotocol

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// LoadPackageApproval reads the separately installed trust policy. Package
// provenance metadata cannot create its own approval.
func LoadPackageApproval(path string) (*PackageApproval, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errorf(CodeInvalidInput, "package approval path is not canonical")
	}
	info, err := safeOwnedFile(path)
	if err != nil || info.Size() > 64*1024 {
		return nil, errorf(CodeInvalidInput, "package approval is missing or unsafe")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errorf(CodeInvalidInput, "package approval read failed")
	}
	var approval PackageApproval
	if err := decodeStrict(data, &approval); err != nil {
		return nil, errorf(CodeInvalidInput, "package approval schema rejected")
	}
	return &approval, nil
}

// SigningVerifier observes the package bytes through the host platform verifier.
// Tests may inject a synthetic verifier; production never accepts metadata as proof.
type SigningVerifier func(packagePath, executablePath string) (string, error)

const (
	codesignExecutablePath = "/usr/bin/codesign"
	plutilExecutablePath   = "/usr/bin/plutil"
)

var (
	codesignCommandContext = exec.CommandContext
	plutilCommandContext   = exec.CommandContext
)

func codesignSigningIdentity(packagePath, executablePath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	verify := codesignCommandContext(ctx, codesignExecutablePath, "--verify", "--deep", "--strict", "--verbose=2", packagePath)
	if _, err := verify.CombinedOutput(); err != nil {
		return "", errorf(CodeInvalidInput, "package signature verification failed")
	}
	// A JavaScript entrypoint is sealed package data, not a Mach-O. Inspect
	// identity on the bundle executable named by its fixed Info.plist instead.
	infoPath := filepath.Join(packagePath, "Contents", "Info.plist")
	if _, err := safeOwnedFile(infoPath); err != nil {
		return "", errorf(CodeInvalidInput, "package Info.plist is unsafe")
	}
	lookup := plutilCommandContext(ctx, plutilExecutablePath, "-extract", "CFBundleExecutable", "raw", "-o", "-", infoPath)
	bundleOutput, err := lookup.Output()
	bundleName := strings.TrimSpace(string(bundleOutput))
	if err != nil || filepath.Base(bundleName) != bundleName || bundleName == "." || bundleName == "" {
		return "", errorf(CodeInvalidInput, "CFBundleExecutable is invalid")
	}
	mainExecutable := filepath.Join(packagePath, "Contents", "MacOS", bundleName)
	mainExecutable, err = filepath.EvalSymlinks(mainExecutable)
	relativeMain, relErr := filepath.Rel(packagePath, mainExecutable)
	if err != nil || relErr != nil || !filepath.IsAbs(mainExecutable) || filepath.Clean(mainExecutable) != mainExecutable || relativeMain == ".." || strings.HasPrefix(relativeMain, ".."+string(filepath.Separator)) {
		return "", errorf(CodeInvalidInput, "CFBundleExecutable is unavailable")
	}
	if info, statErr := os.Lstat(mainExecutable); statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return "", errorf(CodeInvalidInput, "CFBundleExecutable is unavailable")
	}
	inspect := codesignCommandContext(ctx, codesignExecutablePath, "-dv", "--verbose=4", mainExecutable)
	output, err := inspect.CombinedOutput()
	if err != nil {
		return "", errorf(CodeInvalidInput, "executable signing identity unavailable")
	}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Authority=") {
			identity := strings.TrimSpace(strings.TrimPrefix(line, "Authority="))
			if identity != "" && !strings.EqualFold(identity, "ad hoc") {
				return identity, nil
			}
		}
	}
	if bytes.Contains(output, []byte("Signature=adhoc")) {
		return "", errorf(CodeInvalidInput, "ad hoc signing is not approved")
	}
	return "", errorf(CodeInvalidInput, "platform signing identity missing")
}
