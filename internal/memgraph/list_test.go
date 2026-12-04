package memgraph

import (
	"strings"
	"testing"
)

func TestListReturnsEveryNodeWithoutQuery(t *testing.T) {
	g, err := Open(ScopeRepo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		if _, err := g.AddNode("user", Node{Label: "item", Kind: "text", Content: "body"}); err != nil {
			t.Fatal(err)
		}
	}
	hits, err := g.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 60 {
		t.Fatalf("got %d nodes, want 60 (Search would cap at 50)", len(hits))
	}
}

func TestListPreviewsLongContentAndGetReturnsAll(t *testing.T) {
	g, _ := Open(ScopeRepo, t.TempDir())
	long := strings.Repeat("x", previewSize*3)
	n, err := g.AddNode("user", Node{Label: "big", Kind: "text", Content: long})
	if err != nil {
		t.Fatal(err)
	}
	hits, _ := g.List()
	if len(hits) != 1 || !hits[0].Truncated || len(hits[0].Node.Content) != previewSize {
		t.Fatalf("list should preview long content: %+v", hits)
	}
	full, err := g.Get(n.ID)
	if err != nil || full.Node.Content != long {
		t.Fatalf("Get must return the full content, err=%v", err)
	}
}

func TestListEmptyGraph(t *testing.T) {
	g, _ := Open(ScopeRepo, t.TempDir())
	hits, err := g.List()
	if err != nil || hits == nil || len(hits) != 0 {
		t.Fatalf("want empty non-nil list, got %v, %v", hits, err)
	}
}
