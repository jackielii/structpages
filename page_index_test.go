package structpages

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"testing"
)

// The lookup indexes stand in for tree scans and id building on every
// call, so these tests check each against the uncached computation over
// whole trees.

// TestComponentIDCache_matchesBuild pins that cached component ids equal
// freshly built ones, raw and as selectors, with full-path and hashed
// ids.
func TestComponentIDCache_matchesBuild(t *testing.T) {
	for _, hashed := range []bool{false, true} {
		var opts []Option
		if !hashed {
			opts = append(opts, WithFullPathIDs())
		}
		sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", opts...)
		if err != nil {
			t.Fatal(err)
		}
		pc := sp.pc
		n := 0
		for pn := range pc.root.All() {
			for name := range pn.Components {
				n++
				for _, raw := range []bool{true, false} {
					if got, want := pc.componentID(pn, name, raw), pc.buildComponentID(pn, name, raw); got != want {
						t.Errorf("hashed %v: componentID(%s, %s, %v) = %q, want %q",
							hashed, pn.FullRoute(), name, raw, got, want)
					}
				}
			}
		}
		if n == 0 {
			t.Fatal("tree has no components")
		}
	}
}

// TestComponentIDCache_staleForm pins that a cache built for one id
// form is not used after hashIDs changes, as on a hand-built
// parseContext.
func TestComponentIDCache_staleForm(t *testing.T) {
	pc, err := parsePageTree("/", &degRoot{})
	if err != nil {
		t.Fatal(err)
	}
	pc.buildIndexes()
	pc.fullPath = true
	for pn := range pc.root.All() {
		for name := range pn.Components {
			if got, want := pc.componentID(pn, name, true), pc.buildComponentID(pn, name, true); got != want {
				t.Errorf("componentID(%s, %s) = %q, want %q", pn.FullRoute(), name, got, want)
			}
		}
	}
}

// TestMethodIndex_matchesTreeScan pins that method-based page lookups
// find the nodes a scan of the tree does: the receiver's mounts for
// method expressions and method values, the nodes having a method for a
// Ref, and method presence on pointer types.
func TestMethodIndex_matchesTreeScan(t *testing.T) {
	sp, err := Mount(http.NewServeMux(), lookupRoot{}, "/", "Root")
	if err != nil {
		t.Fatal(err)
	}
	pc := sp.pc

	scan := func(keep func(*PageNode) bool) []*PageNode {
		var out []*PageNode
		for node := range pc.root.All() {
			if keep(node) {
				out = append(out, node)
			}
		}
		return out
	}

	exprs := []any{
		lkRegion.Rows, lkRegion{}.Rows,
		lkTwice.Rows, lkTwice{}.Rows,
		lookupLeaf[lkS3, lkL2].Page, lookupLeaf[lkS3, lkL2]{}.Page,
	}
	for _, expr := range exprs {
		info, err := extractMethodInfo(expr)
		if err != nil {
			t.Fatal(err)
		}
		want := scan(func(n *PageNode) bool {
			if !info.receiverIs(n.Value.Type()) {
				return false
			}
			if info.isBound {
				_, found := n.Value.Type().MethodByName(info.methodName)
				return found
			}
			return true
		})
		if len(want) == 0 {
			t.Fatalf("%s: scan found no nodes", info.receiverString())
		}
		// Twice, so the second call reads the bound-method memo.
		for range 2 {
			if got := pc.collectPageNodesForMethod(info); !slices.Equal(got, want) {
				t.Errorf("%s.%s (bound %v): got %d nodes, want %d",
					info.receiverString(), info.methodName, info.isBound, len(got), len(want))
			}
		}
	}

	for _, name := range []string{"Page", "Rows", "Nope"} {
		want := scan(func(n *PageNode) bool {
			_, found := n.Value.Type().MethodByName(name)
			return found
		})
		if got := findPagesWithMethod(pc, name); !slices.Equal(got, want) {
			t.Errorf("findPagesWithMethod(%q): got %d nodes, want %d", name, len(got), len(want))
		}
	}

	for node := range pc.root.All() {
		pt := pointerType(node.Value.Type())
		for _, name := range []string{"Page", "Rows", "Nope"} {
			_, want := pt.MethodByName(name)
			if got := pc.hasMethod(pt, name); got != want {
				t.Errorf("hasMethod(%s, %q) = %v, want %v", pt, name, got, want)
			}
		}
	}
	// A type outside the tree falls back to reflection.
	outside := reflect.TypeFor[*testComponent]()
	if !pc.hasMethod(outside, "Render") || pc.hasMethod(outside, "Nope") {
		t.Error("hasMethod disagrees with reflection for a type outside the index")
	}
}

// TestEscapeKey_unescapedKeyIsReturnedAsIs pins the fast path: a key of
// only id-safe bytes escapes to itself.
func TestEscapeKey_unescapedKeyIsReturnedAsIs(t *testing.T) {
	for _, key := range []string{"42", "row-7", "AbC-09"} {
		if got := escapeKey(key); got != key {
			t.Errorf("escapeKey(%q) = %q", key, got)
		}
	}
	for _, key := range []string{"a_b", "a b", "é", "a.b"} {
		if got := escapeKey(key); got == key {
			t.Errorf("escapeKey(%q) left it unescaped", key)
		}
	}
}

// TestFunctionIDCache pins that a standalone function's ids are cached
// after the first call: correct in both forms, the same strings every
// time, and free of allocations.
func TestFunctionIDCache(t *testing.T) {
	sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App")
	if err != nil {
		t.Fatal(err)
	}
	ctx := sp.PageContext(context.Background())
	const want = "structpages-another-standalone-widget"
	for range 2 {
		if got, idErr := ID(ctx, AnotherStandaloneWidget); idErr != nil || got != want {
			t.Fatalf("ID = %q, %v; want %q", got, idErr, want)
		}
		if got, idErr := IDTarget(ctx, AnotherStandaloneWidget); idErr != nil || got != "#"+want {
			t.Fatalf("IDTarget = %q, %v; want %q", got, idErr, "#"+want)
		}
	}
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = ID(ctx, AnotherStandaloneWidget)
		_, _ = IDTarget(ctx, AnotherStandaloneWidget)
	})
	if allocs != 0 {
		t.Errorf("cached function ids allocate %v times per ID+IDTarget, want 0", allocs)
	}
}
