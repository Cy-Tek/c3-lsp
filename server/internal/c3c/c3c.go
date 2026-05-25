package c3c

import (
	"bytes"
	"log"
	"os/exec"
	"regexp"

	"github.com/pherrymason/c3-lsp/pkg/option"
)

// binaryPath resolves the c3c executable to run from the optional user setting.
func binaryPath(c3Path option.Option[string]) string {
	binary := "c3c"
	if c3Path.IsSome() {
		binary = c3Path.Get()
	}
	return binary
}

// GetC3Version runs c3c --version and returns the compiler version banner.
//
// Missing binaries, command failures, and unexpected output return None so
// server configuration can fall back to the configured or supported version.
func GetC3Version(c3Path option.Option[string]) option.Option[string] {
	binary := binaryPath(c3Path)
	command := exec.Command(binary, "--version")
	var out bytes.Buffer
	var stdErr bytes.Buffer

	// set the output to our variable
	command.Stdout = &out
	command.Stderr = &stdErr

	err := command.Run()
	if err != nil {
		// Could not get version from c3c
		log.Printf("Could not get c3c version")
	} else {
		version := parseC3VersionOutput(out.String())
		if version.IsSome() {
			log.Printf("C3 Version found: %s", version.Get())
			return version
		}
		log.Printf("C3 Version not found")
	}

	return option.None[string]()
}

// parseC3VersionOutput extracts the compiler version from c3c --version output.
//
// C3 0.8 release binaries may include a patch suffix such as 0.8.0_3, so the
// matcher accepts a semantic version plus an optional underscore suffix while
// still returning None for unrelated command output.
func parseC3VersionOutput(output string) option.Option[string] {
	re := regexp.MustCompile(`C3 Compiler Version:\s+(\d+\.\d+\.\d+(?:_\d+)?)`)
	match := re.FindStringSubmatch(output)
	if len(match) > 1 {
		return option.Some(match[1])
	}

	return option.None[string]()
}

func CheckC3ErrorsCommand(c3Options C3Opts, projectPath string) (bytes.Buffer, bytes.Buffer, error) {
	binary := binaryPath(c3Options.Path)

	args := []string{"build", "--lsp"}
	if len(c3Options.CompileArgs) > 0 {
		args = append(args, c3Options.CompileArgs...)
	}

	command := exec.Command(binary, args...)
	command.Dir = projectPath

	// set var to get the output
	var out bytes.Buffer
	var stdErr bytes.Buffer

	// set the output to our variable
	command.Stdout = &out
	command.Stderr = &stdErr

	err := command.Run()

	return out, stdErr, err
}
