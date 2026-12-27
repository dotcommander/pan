package config

import (
	"fmt"
	"sort"
	"time"
)

type OutgoingGitRules struct {
	Timeout        time.Duration `yaml:"timeout" json:"timeout"`
	MaxLogBytes    int           `yaml:"max_log_bytes" json:"max_log_bytes"`
	MaxHeaderBytes int           `yaml:"max_header_bytes" json:"max_header_bytes"`
	MaxStderrBytes int           `yaml:"max_stderr_bytes" json:"max_stderr_bytes"`
}

func (r OutgoingGitRules) Normalized() OutgoingGitRules {
	d := Default().OutgoingGit
	if r.Timeout == 0 {
		r.Timeout = d.Timeout
	}
	if r.MaxLogBytes == 0 {
		r.MaxLogBytes = d.MaxLogBytes
	}
	if r.MaxHeaderBytes == 0 {
		r.MaxHeaderBytes = d.MaxHeaderBytes
	}
	if r.MaxStderrBytes == 0 {
		r.MaxStderrBytes = d.MaxStderrBytes
	}
	return r
}
func (c Config) validateProcessLimits() error {
	values := map[string]int64{
		"lsp.max_frame_bytes": int64(c.Lsp.MaxFrameBytes), "lsp.max_header_line_bytes": int64(c.Lsp.MaxHeaderLineBytes), "lsp.max_header_bytes": int64(c.Lsp.MaxHeaderBytes), "lsp.max_headers": int64(c.Lsp.MaxHeaders),
		"improve.max_stdout_bytes": int64(c.Improve.MaxStdoutBytes), "improve.max_stderr_bytes": int64(c.Improve.MaxStderrBytes),
		"outgoing_git.timeout": int64(c.OutgoingGit.Timeout), "outgoing_git.max_log_bytes": int64(c.OutgoingGit.MaxLogBytes), "outgoing_git.max_header_bytes": int64(c.OutgoingGit.MaxHeaderBytes), "outgoing_git.max_stderr_bytes": int64(c.OutgoingGit.MaxStderrBytes),
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := values[key]
		if value < 0 {
			return fmt.Errorf("config: %s must not be negative", key)
		}
	}
	return nil
}
