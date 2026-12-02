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

// TestFullPathIDs pins the full-path recipe: the whole field-name path and
// the method, however long.
func TestFullPathIDs(t *testing.T) {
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
		sp, err := Mount(http.NewServeMux(), tc.root, "/", "App", WithIDFunc(fullPathID))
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

// TestID_hashedByDefault pins the default form: leaf, a 6-hex hash of the
// path and the method. Two pages sharing a leaf name get distinct hashes,
// each id depends on its own path alone, and Parse agrees with Mount.
func TestID_hashedByDefault(t *testing.T) {
	hashed := regexp.MustCompile(`^item-[0-9a-f]{6}-box$`)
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
			t.Errorf("hashed id %q is not item-<6 hex>-box", id)
		}
	}
	if alpha == beta {
		t.Fatalf("hashed ids collide despite distinct paths: %q", alpha)
	}
	if want := "item-" + pathHash([]string{"alpha", "item"}) + "-box"; alpha != want {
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
	if want := "item-" + pathHash(path) + "-box"; got != want || strings.Contains(got, "organisations") {
		t.Errorf("deep hashed id = %q, want %q", got, want)
	}
}

// TestWithIDFunc pins a caller's id function: it gets the page's id path
// and the method, its result is the whole id (a bare hash works), the
// last option wins, and Mount rejects invalid and colliding ids.
func TestWithIDFunc(t *testing.T) {
	var seen [][]string
	initials := func(path []string) string {
		seen = append(seen, path)
		var b strings.Builder
		for _, seg := range path {
			b.WriteByte(seg[0])
		}
		return b.String()
	}
	sp, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDFunc(initials))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		expr any
		want string
	}{
		{[]any{degAlpha{}, degComp.Box}, "aib"},
		{[]any{degBeta{}, degComp.Box}, "bib"},
	} {
		if got, idErr := sp.ID(tc.expr); idErr != nil || got != tc.want {
			t.Errorf("ID = %q, %v; want %q", got, idErr, tc.want)
		}
	}
	if !containsPath(seen, "alpha", "item", "box") {
		t.Errorf("id function got paths %q, want one of them [alpha item box]", seen)
	}

	// A bare hash of the whole path, letter first.
	hashOnly := func(path []string) string { return "c" + pathHash(path) }
	hashed, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDFunc(hashOnly))
	if err != nil {
		t.Fatal(err)
	}
	want := "c" + pathHash([]string{"alpha", "item", "box"})
	if got, idErr := hashed.ID([]any{degAlpha{}, degComp.Box}); idErr != nil || got != want {
		t.Errorf("hash only: ID = %q, %v; want %q", got, idErr, want)
	}

	for _, tc := range []struct {
		name string
		f    func([]string) string
		want string
	}{
		{"empty", func([]string) string { return "" }, "is empty"},
		{"digit first", func(p []string) string { return "0" + pathHash(p) }, "doesn't start with a letter"},
		{"hyphen first", func([]string) string { return "-ab" }, "doesn't start with a letter"},
		{"trailing hyphen", func([]string) string { return "ab-" }, "ends with '-'"},
		{"key separator", func([]string) string { return "a--b" }, "Key's separator"},
		{"space", func([]string) string { return "a b" }, "contains ' '"},
		{"collision", func([]string) string { return "same" }, "is produced by both"},
	} {
		_, mountErr := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDFunc(tc.f))
		if mountErr == nil || !strings.Contains(mountErr.Error(), tc.want) {
			t.Errorf("%s: Mount error %v, want one containing %q", tc.name, mountErr, tc.want)
		}
	}

	// The last option wins.
	last, err := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDFunc(initials), WithIDFunc(fullPathID))
	if err != nil {
		t.Fatal(err)
	}
	if got, idErr := last.ID([]any{degAlpha{}, degComp.Box}); idErr != nil || got != "alpha-item-box" {
		t.Errorf("last option: ID = %q, %v; want %q", got, idErr, "alpha-item-box")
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

// fullPathID joins the whole id path: the full-path recipe in WithIDFunc's
// docs, "jobs-job-detail-summary".
func fullPathID(path []string) string {
	return strings.Join(path, "-")
}

// parsePageTreeFullPath and mountFullPath build trees with full-path ids,
// for tests about which page and method an id resolves to: the path in
// the expected id says it.
func parsePageTreeFullPath(route string, page any, args ...any) (*parseContext, error) {
	return parsePageTreeWith(fullPathID, route, page, args...)
}

func mountFullPath(mux Mux, page any, route, title string, options ...Option) (*StructPages, error) {
	return Mount(mux, page, route, title, append(options, WithIDFunc(fullPathID))...)
}

type idUniLeaf struct{}

func (idUniLeaf) Page() component { return testComponent{} }

type idUniRoot struct {
	Übersicht idUniLeaf `route:"/u U"`
}

// TestID_defaultAcceptsAnyFieldName pins that default ids aren't run
// through WithIDFunc's rules: a tree that mounted before keeps mounting.
// A custom function may use letters of any script too.
func TestID_defaultAcceptsAnyFieldName(t *testing.T) {
	sp, err := Mount(http.NewServeMux(), idUniRoot{}, "/", "App")
	if err != nil {
		t.Fatalf("default ids: %v", err)
	}
	if got, idErr := sp.ID([]any{idUniLeaf.Page}); idErr != nil || !strings.HasPrefix(got, "übersicht-") {
		t.Errorf("ID = %q, %v; want übersicht-<hash>-page", got, idErr)
	}
	if _, err := Mount(http.NewServeMux(), idUniRoot{}, "/", "App", WithIDFunc(fullPathID)); err != nil {
		t.Errorf("full path with a non-ASCII letter first: %v", err)
	}
}

type idCollList struct{}

func (idCollList) Page() component { return testComponent{} }
func (idCollList) Row() component  { return testComponent{} }

type idCollUsers struct {
	List idCollList `route:"/list List"`
}

func (idCollUsers) Page() component    { return testComponent{} }
func (idCollUsers) ListRow() component { return testComponent{} }

type idCollRoot struct {
	Users idCollUsers `route:"/users Users"`
}

// TestWithIDFunc_collisionAndOneCall pins that joined paths can collide
// where the default doesn't, that Mount names the function in the error,
// and that Mount calls the function once per component, so what it
// checks is what it serves.
func TestWithIDFunc_collisionAndOneCall(t *testing.T) {
	if _, err := Mount(http.NewServeMux(), idCollRoot{}, "/", "App"); err != nil {
		t.Fatalf("default ids: %v", err)
	}
	_, err := Mount(http.NewServeMux(), idCollRoot{}, "/", "App", WithIDFunc(fullPathID))
	if err == nil || !strings.Contains(err.Error(), `"users-list-row"`) || !strings.Contains(err.Error(), "WithIDFunc") {
		t.Errorf("full path: Mount error %v, want the users-list-row collision naming WithIDFunc", err)
	}

	calls := 0
	counting := func(path []string) string { calls++; return fullPathID(path) }
	if _, mountErr := Mount(http.NewServeMux(), &degRoot{}, "/", "App", WithIDFunc(counting)); mountErr != nil {
		t.Fatal(mountErr)
	}
	components := 0
	pc, err := parsePageTree("/", &degRoot{})
	if err != nil {
		t.Fatal(err)
	}
	for pn := range pc.root.All() {
		components += len(pn.Components)
	}
	if calls != components {
		t.Errorf("WithIDFunc's function called %d times at Mount, want once per component (%d)", calls, components)
	}
}
