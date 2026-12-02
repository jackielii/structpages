package structpages

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

type degComp struct{}

func (degComp) Box() component { return testComponent{"Box"} }

type degAlpha struct {
	Item degComp `route:"/item A"`
}

type degBeta struct {
	Item degComp `route:"/item B"`
}

// Two mounts of the same component under different parents share the leaf
// name "Item", so hashed ids tell them apart by the hash of their path.
type degRoot struct {
	Alpha degAlpha `route:"/alpha Alpha"`
	Beta  degBeta  `route:"/beta Beta"`
}

// deepRoot nests a page well past any length an id used to be cut at.
type deepRoot struct {
	Organisations deepOrgs `route:"/orgs Organisations"`
}
type deepOrgs struct {
	Organisation deepOrg `route:"/{orgID} Organisation"`
}
type deepOrg struct {
	Engineering deepEng `route:"/engineering Engineering"`
}
type deepEng struct {
	ReportTemplates deepTemplates `route:"/report-templates Report templates"`
}
type deepTemplates struct {
	Item degComp `route:"/{templateID} Template"`
}

// TestID_FullPath pins the default: an id is the whole field-name path
// and the method, however long.
func TestID_FullPath(t *testing.T) {
	for _, tc := range []struct {
		root any
		expr any
		want string
	}{
		{&deepRoot{}, []any{deepTemplates{}, degComp.Box}, "organisations-organisation-engineering-report-templates-item-box"},
		{&degRoot{}, []any{degAlpha{}, degComp.Box}, "alpha-item-box"},
		{&degRoot{}, []any{degBeta{}, degComp.Box}, "beta-item-box"},
	} {
		sp, err := Mount(http.NewServeMux(), tc.root, "/", "App")
		if err != nil {
			t.Fatal(err)
		}
		got, err := sp.ID(tc.expr)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("ID = %q, want %q", got, tc.want)
		}
	}
}

// TestWithHashedIDs pins the hashed form: leaf, method and a 6-hex hash of
// the path. Two pages sharing a leaf name get distinct hashes, each id
// depends on its own path alone, and Parse agrees with Mount.
func TestWithHashedIDs(t *testing.T) {
	hashed := regexp.MustCompile(`^item-box-[0-9a-f]{6}$`)
	sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithHashedIDs())
	if err != nil {
		t.Fatal(err)
	}
	alpha, err := sp.ID([]any{degAlpha{}, degComp.Box})
	if err != nil {
		t.Fatal(err)
	}
	beta, err := sp.ID([]any{degBeta{}, degComp.Box})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{alpha, beta} {
		if !hashed.MatchString(id) {
			t.Errorf("hashed id %q is not item-box-<6 hex>", id)
		}
	}
	if alpha == beta {
		t.Fatalf("hashed ids collide despite distinct paths: %q", alpha)
	}
	if want := "item-box-" + pathHash([]string{"alpha", "item"}); alpha != want {
		t.Errorf("hashed id = %q, want %q (hash of the page's own path)", alpha, want)
	}

	target, err := sp.IDTarget([]any{degAlpha{}, degComp.Box})
	if err != nil {
		t.Fatal(err)
	}
	if target != "#"+alpha {
		t.Errorf("IDTarget = %q, want %q", target, "#"+alpha)
	}

	parsed, err := Parse(&degRoot{}, "/", "App", WithHashedIDs())
	if err != nil {
		t.Fatal(err)
	}
	ctx := parsed.PageContext(context.Background())
	if got, err := ID(ctx, []any{degAlpha{}, degComp.Box}); err != nil || got != alpha {
		t.Errorf("Parse with WithHashedIDs: ID = %q, %v; want Mount's %q", got, err, alpha)
	}

	// Ids depend only on a page's own path: the deep tree's hashed id
	// is the hash of its path, not influenced by other pages.
	deep, err := Mount(http.NewServeMux(), &deepRoot{}, "/", "App", WithHashedIDs())
	if err != nil {
		t.Fatal(err)
	}
	got, err := deep.ID([]any{deepTemplates{}, degComp.Box})
	if err != nil {
		t.Fatal(err)
	}
	path := []string{"organisations", "organisation", "engineering", "report-templates", "item"}
	if want := "item-box-" + pathHash(path); got != want || strings.Contains(got, "organisations") {
		t.Errorf("deep hashed id = %q, want %q", got, want)
	}
}
