package app

import (
	"net/http"

	"github.com/jackielii/structpages"
)

type step struct{}

func (step) ServeHTTP(http.ResponseWriter, *http.Request) {}

type job struct {
	Step step `route:"/steps/{stepID} Step"`
}

type root struct {
	Job   job  `route:"/jobs/{jobID} Job"`
	Item  step `route:"/items/{id} Item"`
	Edit  step `route:"GET /x/{ID}/edit Edit"`
	Files step `route:"/files/{path...} Files"`
	// A deliberate {id}, silenced.
	//structpages:lint:ignore generic-param
	Legacy step   `route:"/legacy/{id} Legacy"`
	Home   step   `route:"/{$} Home"`
	Other  string `json:"id"`
}

func Routes(mux *http.ServeMux) error {
	_, err := structpages.Mount(mux, root{}, "/", "App")
	return err
}
