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

func codesignSigningIdentity(packagePath, executablePath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	verify := exec.CommandContext(ctx, "codesign", "--verify", "--strict", "--verbose=2", packagePath)
	if _, err := verify.CombinedOutput(); err != nil {
		return "", errorf(CodeInvalidInput, "package signature verification failed")
	}
	inspect := exec.CommandContext(ctx, "codesign", "-dv", "--verbose=4", executablePath)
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
