package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"gopkg.in/yaml.v3"

	"github.com/mpyw/mutpatch/internal/input"
	"github.com/mpyw/mutpatch/internal/runner"
)

type configFile struct {
	Build  string            `yaml:"build"`
	Copy   []string          `yaml:"copy"`
	Env    map[string]string `yaml:"env"`
	Checks []configCheck     `yaml:"checks"`
}

// configCheck is about the checks that it matches. A build or copy that it does
// not state is the one of the file.
type configCheck struct {
	Match    string    `yaml:"match"`
	Packages []string  `yaml:"packages"`
	Tags     string    `yaml:"tags"`
	Files    []string  `yaml:"files"`
	Exclude  []string  `yaml:"exclude"`
	Build    *string   `yaml:"build"`
	Copy     *[]string `yaml:"copy"`
	Overlay  bool      `yaml:"overlay"`
	Serial   bool      `yaml:"serial"`
}

// configUnknownRE matches yaml's error for an unknown key, which names a Go type.
var configUnknownRE = regexp.MustCompile(`field (\S+) not found in type \S+`)

// readConfig reads the settings that all mutants share. The file may be missing.
//
//declscope:shared // command.go reads it
func readConfig(path string) (runner.Config, error) {
	file := configFile{}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return runner.Config{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return runner.Config{}, fmt.Errorf("%s: %s", path, configUnknownRE.ReplaceAllString(err.Error(), "unknown key $1"))
	}
	cfg := runner.Config{Env: file.Env, Rest: input.Rule{Build: file.Build, Copy: file.Copy}}
	for _, c := range file.Checks {
		re, err := regexp.Compile(c.Match)
		if err != nil || c.Match == "" {
			return cfg, fmt.Errorf("%s: match is %q, not a regular expression", path, c.Match)
		}
		rule := input.Rule{Check: re, Packages: c.Packages, Tags: c.Tags, Files: c.Files, Exclude: c.Exclude, Build: file.Build, Copy: file.Copy, Overlay: c.Overlay, Serial: c.Serial}
		if c.Build != nil {
			rule.Build = *c.Build
		}
		if c.Copy != nil {
			rule.Copy = *c.Copy
		}
		if err := rule.Validate(); err != nil {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
		cfg.Checks = append(cfg.Checks, rule)
	}
	return cfg, nil
}
