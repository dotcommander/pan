package spec

import "net/url"

// Summary holds display-ready metadata for a served pipeline page.
type Summary struct {
	Title      string
	Breadcrumb string
	Basename   string
	Collection string
	SourcePath string
	PhaseCount int
	StoreCount int
}

// URL returns the unambiguous route for this spec.
func (s Summary) URL() string {
	if s.Collection == "" {
		return "/" + url.PathEscape(s.Basename)
	}
	return "/" + url.PathEscape(s.Collection) + "/" + url.PathEscape(s.Basename)
}

// AsSummary builds display metadata for a parsed pipeline spec.
func (s *Spec) AsSummary(sourcePath, collection, basename string) Summary {
	return Summary{
		Title:      s.Title,
		Breadcrumb: s.Breadcrumb,
		Basename:   basename,
		Collection: collection,
		SourcePath: sourcePath,
		PhaseCount: len(s.AllPhases()),
		StoreCount: len(s.Stores),
	}
}

// CollectionSummary describes a named collection of served specs.
type CollectionSummary struct {
	Name       string
	SourcePath string
	Specs      []Summary
}

// URL returns the collection landing route.
func (c CollectionSummary) URL() string { return "/" + url.PathEscape(c.Name) }
