package nativeprotocol

import "testing"

func TestPackageMetadataIsNotSigningProof(t *testing.T) {
	executable, metadata, approval, _ := approvedTestPackage(t)
	approval.signingVerifier = nil
	if _, err := approvedExecutable(executable, metadata, approval); errorCode(err) != CodeInvalidInput {
		t.Fatalf("metadata signing claim accepted without platform proof: %v", err)
	}
}

func TestSyntheticSigningFixtureCannotMasqueradeAsRealProof(t *testing.T) {
	executable, metadata, approval, _ := approvedTestPackage(t)
	approval.signingVerifier = func(_, _ string) (string, error) { return "other-signer", nil }
	if _, err := approvedExecutable(executable, metadata, approval); errorCode(err) != CodeInvalidInput {
		t.Fatalf("mismatched platform signer accepted: %v", err)
	}
}
