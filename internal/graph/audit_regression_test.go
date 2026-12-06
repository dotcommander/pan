package graph

import "testing"

func TestDirectedZeroValueReadyForAddEdge(t *testing.T) {
	t.Parallel()
	var g Directed
	g.AddEdge("a", "b")
	if g.EdgeCount() != 1 || g.OutDegree("a") != 1 || g.InDegree("b") != 1 {
		t.Fatalf("unexpected graph state: count=%d out=%d in=%d", g.EdgeCount(), g.OutDegree("a"), g.InDegree("b"))
	}
}
