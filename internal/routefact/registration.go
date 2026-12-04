// Package routefact shares registration names without asserting receiver types.
package routefact

import (
	"slices"
	"strings"
)

var netHTTP = [...]string{"HandleFunc", "Handle"}
var verbs = [...]string{"Get", "Post", "Put", "Delete", "Patch", "Head", "Options", "Connect", "Trace"}

func IsNetHTTPRegistration(name string) bool {
	return slices.Contains(netHTTP[:], name)
}

func NetHTTPPattern() string { return strings.Join(netHTTP[:], "|") }
func VerbPattern() string    { return strings.Join(verbs[:], "|") }

// HTTPVerb returns the uppercase HTTP method for an exact router method name.
func HTTPVerb(name string) string {
	if slices.Contains(verbs[:], name) {
		return strings.ToUpper(name)
	}
	return ""
}

func IsHTTPMethod(name string) bool {
	for _, verb := range verbs {
		if strings.ToUpper(verb) == name {
			return true
		}
	}
	return false
}
