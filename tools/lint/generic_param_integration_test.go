package lint

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestGenericParam_Integration covers testdata/genericparam: {id} and
// {ID} are flagged where their tag is declared; record-named params, a
// {path...} wildcard, {$}, a suppressed tag and non-route tags are quiet.
func TestGenericParam_Integration(t *testing.T) {
	msg := func(line int, name, route string) string {
		return fmt.Sprintf("app.go:%d: ", line) + "[generic-param] path parameter {" + name + "} in \"" + route +
			"\" doesn't say which record it holds: name it after its record, like {jobID}. A generic name " +
			"blocks nesting one record group in another (a name may appear once along a path), and " +
			"r.PathValue(\"" + name + "\") or a URLFor params map can't tell records apart once trees are composed"
	}
	want := []string{
		msg(19, "id", "/items/{id}"),
		msg(20, "ID", "/x/{ID}/edit"),
	}
	got := categoryDiags(t, "testdata/genericparam", genericParamCategory)
	slices.Sort(got)
	got = slices.Compact(got)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("generic-param findings (-want +got):\n%s", diff)
	}
}

func TestRouteParams(t *testing.T) {
	got := routeParams("/a/{jobID}/b/{path...}/{$}")
	if want := []string{"jobID", "path"}; !slices.Equal(got, want) {
		t.Errorf("routeParams = %q, want %q", got, want)
	}
}
