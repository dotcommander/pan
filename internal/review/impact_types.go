package review

import "github.com/dotcommander/pan/internal/analyze"

type InterfaceChange struct {
	ProviderRoot string         `json:"-"`
	Base         string         `json:"base"`
	Module       string         `json:"module"`
	Package      string         `json:"package"`
	Interface    string         `json:"interface"`
	Methods      []MethodChange `json:"methods"`
	Limits       []string       `json:"limits,omitempty"`
}

type MethodChange struct {
	Name   string             `json:"name"`
	Kind   string             `json:"kind"` // added, removed, signature_changed
	Before *MethodDeclaration `json:"before,omitempty"`
	After  *MethodDeclaration `json:"after,omitempty"`
}

type MethodDeclaration struct {
	Location  analyze.Location `json:"location"`
	Signature string           `json:"signature"`
	Arity     int              `json:"arity"`
	Variadic  bool             `json:"variadic"`
}

type ImpactSite struct {
	Method      string           `json:"method"`
	Kind        string           `json:"kind"` // caller, implementation, test
	Disposition string           `json:"disposition"`
	Location    analyze.Location `json:"location"`
	Binding     analyze.Location `json:"binding"`
	Reason      string           `json:"reason"`
}
