package retrieval

import "github.com/dotcommander/pan/internal/analyze"

type TraceHop struct {
	Root            string           `json:"root"`
	Kind            string           `json:"kind"`
	Confidence      string           `json:"confidence"`
	Site            analyze.Location `json:"site"`
	Destination     analyze.Location `json:"destination"`
	DestinationRoot string           `json:"destination_root,omitempty"`
}

type TraceEntry struct {
	Symbol analyze.Symbol `json:"symbol"`
	Root   string         `json:"root"`
	Kind   string         `json:"kind"`
	Path   []TraceHop     `json:"path"`
}

type TraceGap struct {
	Root   string           `json:"root"`
	Site   analyze.Location `json:"site"`
	Reason string           `json:"reason"`
}

type TraceCoverage struct {
	Root     string         `json:"root"`
	State    string         `json:"state"`
	Analysis analyze.Status `json:"analysis"`
	Error    string         `json:"error,omitempty"`
}

type TraceTestRecommendation struct {
	Kind             string            `json:"kind"`
	Test             *TraceEntry       `json:"test,omitempty"`
	Reason           string            `json:"reason"`
	Evidence         *analyze.Location `json:"evidence,omitempty"`
	CommandArgs      []string          `json:"command_args,omitempty"`
	WorkingDirectory string            `json:"working_directory,omitempty"`
	Command          string            `json:"command,omitempty"`
}

type TraceReport struct {
	TestRecommendation *TraceTestRecommendation        `json:"test_recommendation,omitempty"`
	Scope              string                          `json:"scope"`
	Coverage           []TraceCoverage                 `json:"coverage"`
	Services           []TraceServicePath              `json:"services,omitempty"`
	UnresolvedJoins    []TraceUnresolvedJoin           `json:"unresolved_joins,omitempty"`
	Bounds             TraceBounds                     `json:"bounds"`
	FrontierCut        bool                            `json:"frontier_cut,omitempty"`
	TargetRoot         string                          `json:"target_root"`
	Target             analyze.Symbol                  `json:"target"`
	Callers            []TraceEntry                    `json:"callers"`
	Tests              []TraceEntry                    `json:"tests"`
	Gaps               []TraceGap                      `json:"gaps,omitempty"`
	Truncations        []analyze.Truncation            `json:"truncations,omitempty"`
	Paths              map[analyze.Location][]TraceHop `json:"-"`
}

type TraceRoute struct {
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Site      analyze.Location  `json:"site"`
	Handler   *analyze.Location `json:"handler,omitempty"`
	HandlerID string            `json:"-"`
}

type TraceRequest struct {
	Method string           `json:"method"`
	Path   string           `json:"path"`
	Site   analyze.Location `json:"site"`
}

type TraceBounds struct {
	CallHops        int `json:"call_hops"`
	Declarations    int `json:"declarations"`
	Callers         int `json:"callers"`
	Tests           int `json:"tests"`
	ServicePaths    int `json:"service_paths"`
	UnresolvedJoins int `json:"unresolved_joins"`
}
