package structpages

import (
	"context"
	"net/http"
	"regexp"
	"slices"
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
// name "Item", so ids tell them apart by the hash of their path.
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

// TestWithFullPathIDs pins full-path ids: the whole field-name path and
// the method, however long.
func TestWithFullPathIDs(t *testing.T) {
	for _, tc := range []struct {
		root any
		expr any
		want string
	}{
		{
			&deepRoot{}, []any{deepTemplates{}, degComp.Box},
			"organisations-organisation-engineering-report-templates-item-box",
		},
		{&degRoot{}, []any{degAlpha{}, degComp.Box}, "alpha-item-box"},
		{&degRoot{}, []any{degBeta{}, degComp.Box}, "beta-item-box"},
	} {
		sp, err := Mount(http.NewServeMux(), tc.root, "/", "App", WithFullPathIDs())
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

// TestID_hashedByDefault pins the default form: leaf, method and a 6-hex
// hash of the path. Two pages sharing a leaf name get distinct hashes,
// each id depends on its own path alone, and Parse agrees with Mount.
func TestID_hashedByDefault(t *testing.T) {
	hashed := regexp.MustCompile(`^item-box-[0-9a-f]{6}$`)
	sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App")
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

	parsed, err := Parse(&degRoot{}, "/", "App")
	if err != nil {
		t.Fatal(err)
	}
	ctx := parsed.PageContext(context.Background())
	if got, idErr := ID(ctx, []any{degAlpha{}, degComp.Box}); idErr != nil || got != alpha {
		t.Errorf("Parse: ID = %q, %v; want Mount's %q", got, idErr, alpha)
	}

	// Ids depend only on a page's own path: the deep tree's hashed id
	// is the hash of its path, not influenced by other pages.
	deep, err := Mount(http.NewServeMux(), &deepRoot{}, "/", "App")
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

// TestWithIDHash pins a caller's hash function: it gets the page's id
// path, its result ends the id, and Mount rejects a suffix that can't,
// ids that collide, the option twice, and the option with full paths.
func TestWithIDHash(t *testing.T) {
	var seen [][]string
	initials := func(path []string) string {
		seen = append(seen, path)
		var b strings.Builder
		for _, seg := range path {
			b.WriteByte(seg[0])
		}
		return b.String()
	}
	sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDHash(initials))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		expr any
		want string
	}{
		{[]any{degAlpha{}, degComp.Box}, "item-box-ai"},
		{[]any{degBeta{}, degComp.Box}, "item-box-bi"},
	} {
		if got, idErr := sp.ID(tc.expr); idErr != nil || got != tc.want {
			t.Errorf("ID = %q, %v; want %q", got, idErr, tc.want)
		}
	}
	if !containsPath(seen, "alpha", "item") {
		t.Errorf("hash function got paths %q, want one of them [alpha item]", seen)
	}

	for _, tc := range []struct {
		name string
		opts []Option
		want string
	}{
		{"empty", []Option{WithIDHash(func([]string) string { return "" })}, "starts or ends with '-'"},
		{"key separator", []Option{WithIDHash(func([]string) string { return "a--b" })}, "Key's separator"},
		{"edge hyphen", []Option{WithIDHash(func([]string) string { return "ab-" })}, "starts or ends with '-'"},
		{"space", []Option{WithIDHash(func([]string) string { return "a b" })}, "contains ' '"},
		{"collision", []Option{WithIDHash(func([]string) string { return "same" })}, "is produced by both"},
		{"twice", []Option{WithIDHash(initials), WithIDHash(initials)}, "given 2 times"},
		{"with full paths", []Option{WithIDHash(initials), WithFullPathIDs()}, "no effect with WithFullPathIDs"},
	} {
		_, mountErr := Mount(http.NewServeMux(), &degRoot{}, "/", "App", tc.opts...)
		if mountErr == nil || !strings.Contains(mountErr.Error(), tc.want) {
			t.Errorf("%s: Mount error %v, want one containing %q", tc.name, mountErr, tc.want)
		}
	}
}

// containsPath reports whether paths holds the given path.
func containsPath(paths [][]string, want ...string) bool {
	for _, p := range paths {
		if slices.Equal(p, want) {
			return true
		}
	}
	return false
}

// parsePageTreeFullPath and mountFullPath build trees with full-path ids,
// for tests about which page and method an id resolves to: the path in
// the expected id says it.
func parsePageTreeFullPath(route string, page any, args ...any) (*parseContext, error) {
	return parsePageTreeWith(fullPathIDs, route, page, args...)
}

func mountFullPath(mux Mux, page any, route, title string, options ...Option) (*StructPages, error) {
	return Mount(mux, page, route, title, append(options, WithFullPathIDs())...)
}
