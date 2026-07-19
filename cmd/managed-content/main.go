package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/hamster-switch/managed-content/internal/snapshot"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "managed-content:", err)
		os.Exit(1)
	}
}

type warnings []string

func (w *warnings) String() string { return strings.Join(*w, ",") }
func (w *warnings) Set(value string) error {
	*w = append(*w, value)
	return nil
}

func run(args []string) error {
	if len(args) == 0 {
		return usageError()
	}
	switch args[0] {
	case "validate", "build":
		flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
		source := flags.String("source", "content", "content source directory")
		version := flags.String("version", "0.0.0-dev", "candidate content version")
		output := flags.String("output", "dist", "release output directory")
		var acknowledgements warnings
		flags.Var(&acknowledgements, "ack-warning", "explicit warning acknowledgement; repeatable")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if len(flags.Args()) != 0 {
			return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
		}
		acknowledged := map[string]bool{}
		for _, warning := range acknowledgements {
			acknowledged[warning] = true
		}
		if args[0] == "validate" {
			result, err := snapshot.ValidateSource(*source, *version, acknowledged)
			if err != nil {
				return err
			}
			return printJSON(result)
		}
		result, err := snapshot.Build(*source, *output, *version, acknowledged)
		if err != nil {
			return err
		}
		return printJSON(result)
	case "verify":
		flags := flag.NewFlagSet("verify", flag.ContinueOnError)
		manifestPath := flags.String("manifest", "", "manifest path")
		signaturePath := flags.String("signature", "", "signature path")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		manifestBody, err := os.ReadFile(*manifestPath)
		if err != nil {
			return err
		}
		signatureBody, err := os.ReadFile(*signaturePath)
		if err != nil {
			return err
		}
		manifest, err := snapshot.Verify(manifestBody, signatureBody)
		if err != nil {
			return err
		}
		return printJSON(manifest)
	case "diff":
		flags := flag.NewFlagSet("diff", flag.ContinueOnError)
		currentPath := flags.String("current", "", "current adopted manifest")
		candidatePath := flags.String("candidate", "", "verified candidate manifest")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		current, err := snapshot.ParseManifest(*currentPath)
		if err != nil {
			return err
		}
		candidate, err := snapshot.ParseManifest(*candidatePath)
		if err != nil {
			return err
		}
		return printJSON(snapshot.Compare(current, candidate))
	default:
		return usageError()
	}
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func usageError() error {
	return errors.New("usage: managed-content <validate|build|verify|diff> [options]")
}
