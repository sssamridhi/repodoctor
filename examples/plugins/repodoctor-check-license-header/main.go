// Command repodoctor-check-license-header is an example RepoDoctor plugin.
// It flags Go source files that do not start with a license or copyright
// comment.
//
// Install it on PATH and RepoDoctor runs it with every scan:
//
//	go install ./examples/plugins/repodoctor-check-license-header
//	repodoctor checks            # lists "license-header (plugin)"
//	repodoctor scan .
//
// The protocol is two subcommands: "describe" prints the check's ID and
// rules; "run" reads the scan context as JSON on stdin and prints
// diagnostics as JSON on stdout. See internal/plugin for the full schema.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type rule struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
}

type description struct {
	Protocol    int    `json:"protocol"`
	ID          string `json:"id"`
	Description string `json:"description"`
	Rules       []rule `json:"rules"`
}

type input struct {
	Protocol int    `json:"protocol"`
	Root     string `json:"root"`
	Files    []struct {
		Path    string `json:"path"`
		Size    int64  `json:"size"`
		Ignored bool   `json:"ignored"`
	} `json:"files"`
}

type diagnostic struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Description    string `json:"description,omitempty"`
	File           string `json:"file,omitempty"`
	Line           int    `json:"line,omitempty"`
	Recommendation string `json:"recommendation,omitempty"`
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: repodoctor-check-license-header describe|run")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "describe":
		err = json.NewEncoder(os.Stdout).Encode(description{
			Protocol:    1,
			ID:          "license-header",
			Description: "Checks that Go files start with a license or copyright comment",
			Rules: []rule{
				{ID: "license-header.missing", Severity: "warn", Summary: "Go file without a license header"},
			},
		})
	case "run":
		err = run()
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	var in input
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("read input: %w", err)
	}
	out := []diagnostic{}
	for _, f := range in.Files {
		if f.Ignored || !strings.HasSuffix(f.Path, ".go") {
			continue
		}
		ok, err := hasHeader(filepath.Join(in.Root, filepath.FromSlash(f.Path)))
		if err != nil {
			return err
		}
		if !ok {
			out = append(out, diagnostic{
				ID:             "license-header.missing",
				Title:          "No license header",
				File:           f.Path,
				Line:           1,
				Recommendation: "Start the file with a comment naming the copyright holder and license.",
			})
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"diagnostics": out})
}

// hasHeader reports whether the first comment lines mention a license or
// copyright.
func hasHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for i := 0; i < 5 && sc.Scan(); i++ {
		line := strings.ToLower(strings.TrimSpace(sc.Text()))
		if !strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "/*") {
			break
		}
		if strings.Contains(line, "license") || strings.Contains(line, "copyright") {
			return true, nil
		}
	}
	return false, sc.Err()
}
