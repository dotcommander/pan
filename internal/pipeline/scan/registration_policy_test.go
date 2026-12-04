package scan

import "testing"

func TestHandlerMethodVocabularyPreservesFlowCoverage(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Handle", "HandleFunc", "Get", "Post", "Put", "Delete", "Patch", "Method", "Route", "Mount"} {
		if !isHandlerMethod(name) {
			t.Errorf("registration %q excluded", name)
		}
	}
	for _, name := range []string{"Head", "Options", "Connect", "Trace", "GET", "NewRequest"} {
		if isHandlerMethod(name) {
			t.Errorf("registration %q added to flow coverage", name)
		}
	}
}
