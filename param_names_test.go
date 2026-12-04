package structpages

import (
	"net/http"
	"strings"
	"testing"
)

type pnLeaf struct{}

func (pnLeaf) Page() component { return testComponent{} }

type pnNested struct {
	Step pnLeaf `route:"/steps/{id} Step"`
}

type pnNestedRoot struct {
	Job pnNested `route:"/jobs/{id} Job"`
}

type pnOneLevelRoot struct {
	Pair pnLeaf `route:"/a/{id}/b/{id} Pair"`
}

type pnSiblingsRoot struct {
	Job  pnLeaf `route:"/jobs/{id} Job"`
	Step pnLeaf `route:"/steps/{id} Step"`
}

// TestParamNames_repeatedAlongAPath pins that Mount and Parse report a
// path parameter name used twice along one route, at one level or two,
// as an error naming both routes, instead of ServeMux's panic; siblings
// may reuse a name.
func TestParamNames_repeatedAlongAPath(t *testing.T) {
	for _, tc := range []struct {
		name string
		page any
		want []string
	}{
		{"two levels", pnNestedRoot{}, []string{"/jobs/{id}/steps/{id}", "{id}", "already declared by /jobs/{id}"}},
		{"one level", pnOneLevelRoot{}, []string{"/a/{id}/b/{id}", "{id}"}},
	} {
		_, err := Mount(http.NewServeMux(), tc.page, "/", "App")
		if err == nil {
			t.Fatalf("%s: Mount succeeded, want a repeated-parameter error", tc.name)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error %q doesn't contain %q", tc.name, err, w)
			}
		}
		if _, err := Parse(tc.page, "/", "App"); err == nil {
			t.Errorf("%s: Parse succeeded, want the same error", tc.name)
		}
	}
	if _, err := Mount(http.NewServeMux(), pnSiblingsRoot{}, "/", "App"); err != nil {
		t.Errorf("siblings reusing a name: %v", err)
	}
}
