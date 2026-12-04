package lint

import (
	"go/ast"
	"reflect"
	"strconv"
	"strings"
)

// genericParamCategory reports a route tag whose path parameter is a
// generic {id}: a name that doesn't say which record it holds.
//
// A generic name blocks nesting (a record group at /{id} can't hold
// another at /{id}: ServeMux rejects a name repeated along one path), and
// once trees are composed, r.PathValue("id") in middleware and an
// {"id": …} URLFor params map don't say which record they mean. Name the
// parameter after its record, {jobID}. An app that wants {id} anyway
// silences a tag with //structpages:lint:ignore generic-param.
const genericParamCategory = "generic-param"

// checkGenericParams reports every `route:"…"` struct tag in the package
// with a generic path parameter. It reads tags, not the page tree, so a
// page type is checked where it is declared, once, whichever trees mount
// it.
func checkGenericParams(ctx *checkCtx) {
	for _, f := range ctx.pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok || field.Tag == nil {
				return true
			}
			raw, err := strconv.Unquote(field.Tag.Value)
			if err != nil {
				return true
			}
			tag, ok := reflect.StructTag(raw).Lookup("route")
			if !ok {
				return true
			}
			_, route, _ := parseTag(tag)
			for _, name := range routeParams(route) {
				if isGenericParam(name) {
					ctx.report(field.Tag.Pos(), genericParamCategory,
						"path parameter {%s} in %q doesn't say which record it holds: name it after its record, "+
							"like {jobID}. A generic name blocks nesting one record group in another (a name "+
							"may appear once along a path), and r.PathValue(%q) or a URLFor params map can't "+
							"tell records apart once trees are composed",
						name, route, name)
				}
			}
			return true
		})
	}
}

// routeParams returns the names of route's path parameters, without a
// trailing "..."; {$} isn't one.
func routeParams(route string) []string {
	var names []string
	for {
		start := strings.IndexByte(route, '{')
		if start < 0 {
			return names
		}
		end := strings.IndexByte(route[start:], '}')
		if end < 0 {
			return names
		}
		name := strings.TrimSuffix(route[start+1:start+end], "...")
		if name != "$" && name != "" {
			names = append(names, name)
		}
		route = route[start+end+1:]
	}
}

// isGenericParam reports whether name says nothing about its record:
// id in any case.
func isGenericParam(name string) bool {
	return strings.EqualFold(name, "id")
}
