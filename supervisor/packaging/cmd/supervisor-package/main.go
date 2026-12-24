package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	packaging "github.com/legioncodeinc/interstellar-supervisor/packaging"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(arguments []string) error {
	if len(arguments) == 0 {
		return fmt.Errorf("usage: supervisor-package build|verify [flags]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch arguments[0] {
	case "build":
		flags := flag.NewFlagSet("build", flag.ContinueOnError)
		source := flags.String("source", ".", "supervisor module root")
		out := flags.String("out", "", "new or empty artifact directory")
		architecture := flags.String("arch", "current", "current, arm64, amd64, or universal")
		timeout := flags.Duration("timeout", 10*time.Minute, "overall build deadline")
		if err := flags.Parse(arguments[1:]); err != nil || flags.NArg() != 0 {
			return fmt.Errorf("invalid build arguments")
		}
		buildCtx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		result, err := packaging.Build(buildCtx, packaging.BuildOptions{SourceDir: *source, OutDir: *out, Architecture: *architecture})
		if err != nil {
			return err
		}
		return printJSON(result, "")
	case "verify":
		flags := flag.NewFlagSet("verify", flag.ContinueOnError)
		artifactDir := flags.String("artifact-dir", "", "directory containing app, ZIP, and archive-manifest.json")
		previous := flags.String("previous-artifact-dir", "", "optional previous local artifact directory")
		receipt := flags.String("receipt", "", "optional new verification JSON path")
		if err := flags.Parse(arguments[1:]); err != nil || flags.NArg() != 0 {
			return fmt.Errorf("invalid verify arguments")
		}
		report, verifyErr := packaging.Verify(ctx, packaging.VerifyOptions{ArtifactDir: *artifactDir, PreviousArtifactDir: *previous, RuntimeChecks: true})
		if err := printJSON(report, *receipt); err != nil {
			return err
		}
		return verifyErr
	default:
		return fmt.Errorf("unknown packaging command")
	}
}

func printJSON(value any, destination string) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return err
	}
	if destination == "" {
		return nil
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create verification receipt: %w", err)
	}
	_, writeErr := file.Write(append(data, '\n'))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
