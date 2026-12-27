package config

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// JevRules owns the Jev typed-verdict rubric configuration loaded from
// default-config.yaml or user configuration. Go source holds no rubric prose.
type JevRules struct {
	Model         string        `yaml:"model" json:"model"`
	BaseURL       string        `yaml:"base_url" json:"base_url"`
	APIKeyEnv     string        `yaml:"api_key_env" json:"api_key_env"`
	Timeout       time.Duration `yaml:"timeout" json:"timeout"`
	PolicyID      string        `yaml:"policy_id" json:"policy_id"`
	PolicyVersion string        `yaml:"policy_version" json:"policy_version"`
	DimensionID   string        `yaml:"dimension_id" json:"dimension_id"`
	Task          string        `yaml:"task" json:"task"`
	Instruction   string        `yaml:"instruction" json:"instruction"`
	Levels        []string      `yaml:"levels" json:"levels"`
}

// Normalized fills zero JevRules fields from embedded defaults without
// aliasing the default slice.
func (r JevRules) Normalized() JevRules {
	d := Default().ReviewJev
	if r.Model == "" {
		r.Model = d.Model
	}
	if r.BaseURL == "" {
		r.BaseURL = d.BaseURL
	}
	if r.APIKeyEnv == "" {
		r.APIKeyEnv = d.APIKeyEnv
	}
	if r.Timeout == 0 {
		r.Timeout = d.Timeout
	}
	if r.PolicyID == "" {
		r.PolicyID = d.PolicyID
	}
	if r.PolicyVersion == "" {
		r.PolicyVersion = d.PolicyVersion
	}
	if r.DimensionID == "" {
		r.DimensionID = d.DimensionID
	}
	if r.Task == "" {
		r.Task = d.Task
	}
	if r.Instruction == "" {
		r.Instruction = d.Instruction
	}
	if len(r.Levels) == 0 {
		r.Levels = slices.Clone(d.Levels)
	}
	return r
}

func (r JevRules) validate() error {
	if r.Timeout < 0 {
		return errors.New("config: review_jev.timeout must not be negative")
	}
	if strings.TrimSpace(r.Task) == "" {
		return errors.New("config: review_jev.task must not be empty")
	}
	if strings.TrimSpace(r.Instruction) == "" {
		return errors.New("config: review_jev.instruction must not be empty")
	}
	if len(r.Levels) != 5 {
		return errors.New("config: review_jev.levels must define exactly 5 rungs")
	}
	for _, level := range r.Levels {
		if strings.TrimSpace(level) == "" {
			return errors.New("config: review_jev.levels entries must not be empty")
		}
	}
	return nil
}
