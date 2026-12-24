package nativeprotocol

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func syntheticBundle(t *testing.T) (string, string, string) {
	t.Helper()
	packagePath := filepath.Join(t.TempDir(), "Fixture.app")
	macos := filepath.Join(packagePath, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o700); err != nil {
		t.Fatal(err)
	}
	mainExecutable := filepath.Join(macos, "FixtureMain")
	if err := os.WriteFile(mainExecutable, []byte("synthetic signed executable"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packagePath, "Contents", "Info.plist"), []byte("synthetic plist"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(packagePath, "Contents", "Resources", "fixture.cjs")
	if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("synthetic script entrypoint"), 0o700); err != nil {
		t.Fatal(err)
	}
	resolvedPackage, err := filepath.EvalSymlinks(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	return resolvedPackage, filepath.Join(resolvedPackage, "Contents", "MacOS", "FixtureMain"), script
}

func TestCodesignSigningIdentityUsesCFBundleExecutable(t *testing.T) {
	packagePath, mainExecutable, script := syntheticBundle(t)
	root := t.TempDir()
	counterfeitMarker := filepath.Join(root, "counterfeit-executed")
	counterfeit := filepath.Join(root, "codesign")
	if err := os.WriteFile(counterfeit, []byte("#!/bin/sh\nprintf executed > \"$COUNTERFEIT_MARKER\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	codesign := filepath.Join(root, "synthetic-codesign")
	if err := os.WriteFile(codesign, []byte("#!/bin/sh\nif [ \"$1\" = \"-dv\" ]; then printf 'Authority=Synthetic Platform Identity\\n'; fi\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	plutil := filepath.Join(root, "synthetic-plutil")
	if err := os.WriteFile(plutil, []byte("#!/bin/sh\nprintf 'FixtureMain\\n'"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COUNTERFEIT_MARKER", counterfeitMarker)
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	if selected, err := exec.LookPath("codesign"); err != nil || selected != counterfeit {
		t.Fatalf("counterfeit PATH precondition = %q, %v", selected, err)
	}
	originalCodesign, originalPlutil := codesignCommandContext, plutilCommandContext
	t.Cleanup(func() { codesignCommandContext, plutilCommandContext = originalCodesign, originalPlutil })
	var calls [][2]string
	codesignCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, [2]string{name, args[len(args)-1]})
		if name == codesignExecutablePath {
			name = codesign
		}
		return exec.CommandContext(ctx, name, args...)
	}
	plutilCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, [2]string{name, args[len(args)-1]})
		if name == plutilExecutablePath {
			name = plutil
		}
		return exec.CommandContext(ctx, name, args...)
	}
	identity, err := codesignSigningIdentity(packagePath, script)
	if err != nil || identity != "Synthetic Platform Identity" {
		t.Fatalf("identity = %q, error = %v", identity, err)
	}
	expected := [][2]string{{codesignExecutablePath, packagePath}, {plutilExecutablePath, filepath.Join(packagePath, "Contents", "Info.plist")}, {codesignExecutablePath, mainExecutable}}
	if !reflect.DeepEqual(calls, expected) {
		t.Fatalf("platform calls = %#v", calls)
	}
	if _, err := os.Stat(counterfeitMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("counterfeit codesign executed or marker check failed: %v", err)
	}
}

func TestCodesignSigningIdentityRejectsEscapingCFBundleExecutable(t *testing.T) {
	packagePath, _, script := syntheticBundle(t)
	root := t.TempDir()
	codesign := filepath.Join(root, "synthetic-codesign")
	if err := os.WriteFile(codesign, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	plutil := filepath.Join(root, "synthetic-plutil")
	if err := os.WriteFile(plutil, []byte("#!/bin/sh\nprintf ../FixtureMain\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	originalCodesign, originalPlutil := codesignCommandContext, plutilCommandContext
	t.Cleanup(func() { codesignCommandContext, plutilCommandContext = originalCodesign, originalPlutil })
	codesignCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, codesign, args...)
	}
	plutilCommandContext = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, plutil, args...)
	}
	if _, err := codesignSigningIdentity(packagePath, script); errorCode(err) != CodeInvalidInput {
		t.Fatalf("escaping CFBundleExecutable error = %v", err)
	}
}
