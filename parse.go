package structpages

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
)

type parseContext struct {
	root           *PageNode
	args           argRegistry
	segmentCache   map[string][]segment
	segmentCacheMu sync.RWMutex
	// urlPrefix, if non-empty, is prepended to every URL produced by URLFor.
	// Set by WithURLPrefix when structpages is deployed behind something that
	// strips a path prefix (e.g., http.StripPrefix or a reverse proxy). It
	// does NOT affect route registration — that is controlled by Mount's
	// route argument.
	urlPrefix string
	// ids builds component ids (WithIDFunc); nil means defaultID. Set
	// before the tree is checked, never after.
	ids idFunc

	// componentIndex maps every component's generated id to its page and
	// method. Mount and Parse build it once the id options are set.
	componentIndexOnce sync.Once
	componentIndex     map[string]componentRef
	// componentIDs caches each component's generated id, built with
	// componentIndex.
	componentIDs map[componentRef]componentIDs

	// pages indexes the page tree for URLFor and ID lookups. The tree is
	// fixed after parse and lookups run per link, so Mount and Parse build
	// it up front (buildIndexes); a hand-built context builds it on first
	// use.
	pagesOnce sync.Once
	pages     pageIndex
	// boundMatches memoises collectPageNodesForMethod for bound method
	// values, keyed by their *methodInfo (cached per function, so the
	// keys are bounded by the program's method values).
	boundMatches sync.Map
}

// pageIndex holds the page tree's nodes keyed by each way URLFor can name
// one. Slices and first-wins entries keep depth-first walk order, so
// lookups resolve exactly as a scan of p.root.All() would.
type pageIndex struct {
	byType  map[reflect.Type][]*PageNode // keyed by pointerType
	byName  map[string][]*PageNode
	byRoute map[string]*PageNode // FullRoute; first node in walk order
	// byMethod lists the nodes whose value type has each method, for
	// resolving ids from a method value or a Ref naming a method.
	byMethod map[string][]*PageNode
	// ptrMethods records the method names of each node's pointer type,
	// since reflect.Type.MethodByName allocates on every call.
	ptrMethods map[reflect.Type]map[string]bool
	// fullRoute caches each node's FullRoute, which otherwise re-joins
	// every ancestor's route on each call.
	fullRoute map[*PageNode]string
}

// pageIndex returns the page tree's lookup index.
func (p *parseContext) pageIndex() *pageIndex {
	p.pagesOnce.Do(func() {
		p.pages = pageIndex{
			byType:     make(map[reflect.Type][]*PageNode),
			byName:     make(map[string][]*PageNode),
			byRoute:    make(map[string]*PageNode),
			byMethod:   make(map[string][]*PageNode),
			ptrMethods: make(map[reflect.Type]map[string]bool),
			fullRoute:  make(map[*PageNode]string),
		}
		if p.root == nil {
			return
		}
		for node := range p.root.All() {
			pt := pointerType(node.Value.Type())
			p.pages.byType[pt] = append(p.pages.byType[pt], node)
			if p.pages.ptrMethods[pt] == nil {
				names := make(map[string]bool, pt.NumMethod())
				for i := range pt.NumMethod() {
					names[pt.Method(i).Name] = true
				}
				p.pages.ptrMethods[pt] = names
			}
			p.pages.byName[node.Name] = append(p.pages.byName[node.Name], node)
			for i := range node.Value.Type().NumMethod() {
				name := node.Value.Type().Method(i).Name
				p.pages.byMethod[name] = append(p.pages.byMethod[name], node)
			}
			route := node.FullRoute()
			p.pages.fullRoute[node] = route
			if p.pages.byRoute[route] == nil {
				p.pages.byRoute[route] = node
			}
		}
	})
	return &p.pages
}

// fullRoute returns node.FullRoute(), from the index when node is in it.
func (p *parseContext) fullRoute(node *PageNode) string {
	if route, ok := p.pageIndex().fullRoute[node]; ok {
		return route
	}
	return node.FullRoute()
}

// hasMethod reports whether pointer type pt has the named method, from
// the index when pt is a page type in it.
func (p *parseContext) hasMethod(pt reflect.Type, name string) bool {
	if names, ok := p.pageIndex().ptrMethods[pt]; ok {
		return names[name]
	}
	_, found := pt.MethodByName(name)
	return found
}

// componentRef names one page's component.
type componentRef struct {
	page   *PageNode
	method string
}

// componentIDs is one component's generated id, raw and as a CSS
// selector.
type componentIDs struct {
	raw, target string
}

// componentOwner returns the page and method whose generated component id
// is id.
func (p *parseContext) componentOwner(id string) (componentRef, bool) {
	p.buildComponentIndex()
	ref, ok := p.componentIndex[id]
	return ref, ok
}

// buildComponentIndex maps every component's generated id to its page
// and method and back, once; the id options must be set by then. Mount
// and Parse build it through indexComponents, which reports errors.
func (p *parseContext) buildComponentIndex() {
	_ = p.indexComponents()
}

// buildIndexes builds the lookup indexes up front, so no request pays for
// them and none is built from a partly set-up tree.
func (p *parseContext) buildIndexes() {
	p.pageIndex()
	p.buildComponentIndex()
}

func parsePageTree(route string, page any, args ...any) (*parseContext, error) {
	return parsePageTreeWith(nil, route, page, args...)
}

// parsePageTreeWith parses page's tree with the idFunc its element ids
// use (nil for the default), which the id uniqueness check needs.
func parsePageTreeWith(ids idFunc, route string, page any, args ...any) (*parseContext, error) {
	pc := &parseContext{
		args:         make(map[reflect.Type]reflect.Value),
		segmentCache: make(map[string][]segment),
		ids:          ids,
	}
	for _, v := range args {
		if err := pc.args.addArg(v); err != nil {
			return nil, fmt.Errorf("error adding argument to registry: %w", err)
		}
	}
	topNode, err := pc.parsePageTree(route, "", page)
	if err != nil {
		return nil, err
	}
	pc.root = topNode
	pc.assignIDPaths()
	if err := checkParamNames(pc.root, nil); err != nil {
		return nil, err
	}
	if err := pc.indexComponents(); err != nil {
		return nil, err
	}
	return pc, nil
}

func (p *parseContext) parsePageTree(route, fieldName string, page any) (*PageNode, error) {
	if page == nil {
		return nil, fmt.Errorf("page cannot be nil")
	}

	st, pt, err := getStructAndPointerTypes(page)
	if err != nil {
		return nil, err
	}

	item := &PageNode{Value: reflect.ValueOf(page), Name: cmp.Or(fieldName, st.Name())}
	item.Method, item.Route, item.Title = parseTag(route)

	// Parse child fields
	if err := p.parseChildFields(st, item); err != nil {
		return nil, err
	}

	// Process methods
	if err := p.processMethods(st, pt, item); err != nil {
		return nil, err
	}

	return item, nil
}

// getStructAndPointerTypes extracts struct and pointer types from a page
func getStructAndPointerTypes(page any) (structType, pointerType reflect.Type, err error) {
	st := reflect.TypeOf(page) // struct type
	pt := reflect.TypeOf(page) // pointer type
	if st.Kind() == reflect.Pointer {
		st = st.Elem()
	} else {
		pt = reflect.PointerTo(st)
	}

	// Ensure we have a struct type
	if st.Kind() != reflect.Struct {
		return nil, nil, fmt.Errorf("page must be a struct or pointer to struct, got %v", st.Kind())
	}

	return st, pt, nil
}

// parseChildFields parses child fields with route tags
func (p *parseContext) parseChildFields(st reflect.Type, item *PageNode) error {
	for i := range st.NumField() {
		field := st.Field(i)
		route, ok := field.Tag.Lookup("route")
		if !ok {
			continue
		}
		typ := field.Type
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		childPage := reflect.New(typ)
		childItem, err := p.parsePageTree(route, field.Name, childPage.Interface())
		if err != nil {
			return err
		}
		childItem.Parent = item
		item.Children = append(item.Children, childItem)
	}
	return nil
}

// processMethods processes all methods of the page
func (p *parseContext) processMethods(st, pt reflect.Type, item *PageNode) error {
	for _, t := range []reflect.Type{st, pt} {
		for i := range t.NumMethod() {
			method := t.Method(i)
			if isPromotedMethod(&method) {
				continue // skip promoted methods
			}
			if err := p.processMethod(item, &method); err != nil {
				return err
			}
		}
	}
	return nil
}

// processMethod processes a single method
func (p *parseContext) processMethod(item *PageNode, method *reflect.Method) error {
	if isComponent(method) {
		if item.Components == nil {
			item.Components = make(map[string]reflect.Method)
		}
		item.Components[method.Name] = *method
		if item.componentExprs == nil {
			item.componentExprs = make(map[string]any)
		}
		item.componentExprs[method.Name] = method.Func.Interface()
		item.componentNames = append(item.componentNames, method.Name)
		slices.Sort(item.componentNames)
		return nil
	}

	// Only the method named exactly Props is the Props method; other methods
	// ending in "Props" (UserListProps, ...) are ordinary helpers.
	if method.Name == "Props" {
		item.Props = method
		return nil
	}

	switch method.Name {
	case "Middlewares":
		item.Middlewares = method
	case "RequestArgs":
		item.requestArgsMethod = method
	case "Init":
		return p.callInitMethod(item, method)
	}
	return nil
}

// callInitMethod calls the Init method and handles errors
func (p *parseContext) callInitMethod(item *PageNode, method *reflect.Method) error {
	res, err := p.callMethod(item, method)
	if err != nil {
		return fmt.Errorf("error calling Init method on %s: %w", item.Name, err)
	}
	res, err = extractError(res)
	if err != nil {
		return fmt.Errorf("error calling Init method on %s: %w", item.Name, err)
	}
	_ = res
	return nil
}

// callMethod calls method on pn's value, filling its parameters by type
// from args and the WithArgs registry. It is for calls outside a request
// (Init, Middlewares, RequestArgs); callMethodIn also uses request args.
func (p *parseContext) callMethod(
	pn *PageNode, method *reflect.Method, args ...reflect.Value,
) ([]reflect.Value, error) {
	return p.callMethodIn(nil, pn, method, args...)
}

// callMethodIn calls method on pn's value during the request rs, filling
// its parameters by type from args, then rs's request args, then the
// WithArgs registry.
func (p *parseContext) callMethodIn(
	rs *requestScope, pn *PageNode, method *reflect.Method, args ...reflect.Value,
) ([]reflect.Value, error) {
	return p.callMethodWith(rs, pn, method, args, nil)
}

// callMethodWith calls method on pn's value. Its parameters are filled by
// type from args (an exact type first, then the first assignable one, in
// order), then from exactOnly (exact type only), then rs's request args,
// then the WithArgs registry.
func (p *parseContext) callMethodWith(
	rs *requestScope, pn *PageNode, method *reflect.Method, args, exactOnly []reflect.Value,
) ([]reflect.Value, error) {
	if !method.Func.IsValid() {
		return nil, fmt.Errorf("method %s on page %s has no function value", method.Name, pn.Name)
	}
	// Prepare receiver
	v, err := p.prepareReceiver(pn.Value, method)
	if err != nil {
		return nil, err
	}

	availableArgs := newAvailableArgs(pn, args, exactOnly)

	// Prepare method arguments
	in := make([]reflect.Value, method.Type.NumIn())
	in[0] = v // first argument is the receiver

	// Fill remaining arguments
	if err := p.fillMethodArgs(rs, in, method, availableArgs); err != nil {
		return nil, err
	}

	return method.Func.Call(in), nil
}

// prepareReceiver ensures the receiver matches the method's expectations
func (p *parseContext) prepareReceiver(v reflect.Value, method *reflect.Method) (reflect.Value, error) {
	receiver := method.Type.In(0)

	if receiver.Kind() == reflect.Pointer && v.Kind() != reflect.Pointer {
		if !v.CanAddr() {
			return reflect.Value{}, fmt.Errorf("method %s requires pointer receiver but value of type %s is not addressable",
				formatMethod(method), v.Type())
		}
		v = v.Addr()
	}
	if receiver.Kind() != reflect.Pointer && v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if receiver.Kind() != v.Kind() {
		return reflect.Value{}, fmt.Errorf("method %s receiver type mismatch: expected %s, got %s",
			formatMethod(method), receiver.String(), v.Type().String())
	}
	return v, nil
}

// availableArgs are the values a call's parameters are filled from before
// request args and the registry: values in the order offered, each used at
// most once, with the page's *PageNode and PageNode last; and exactOnly
// values, which fill only a parameter of exactly their type.
type availableArgs struct {
	values    []reflect.Value
	exactOnly []reflect.Value
	used      []bool // over values, then exactOnly
}

func newAvailableArgs(pn *PageNode, args, exactOnly []reflect.Value) *availableArgs {
	a := &availableArgs{}
	for _, arg := range args {
		if arg.IsValid() {
			a.values = append(a.values, arg)
		}
	}
	pnv := reflect.ValueOf(pn)
	a.values = append(a.values, pnv, pnv.Elem())
	for _, arg := range exactOnly {
		if arg.IsValid() {
			a.exactOnly = append(a.exactOnly, arg)
		}
	}
	a.used = make([]bool, len(a.values)+len(a.exactOnly))
	return a
}

// take returns the value for a parameter of type pt: the first unused value
// of exactly pt, then the first unused exactOnly value of exactly pt, then
// the first unused value assignable to pt.
func (a *availableArgs) take(pt reflect.Type) (reflect.Value, bool) {
	for i, v := range a.values {
		if !a.used[i] && v.Type() == pt {
			a.used[i] = true
			return v, true
		}
	}
	for i, v := range a.exactOnly {
		if j := len(a.values) + i; !a.used[j] && v.Type() == pt {
			a.used[j] = true
			return v, true
		}
	}
	for i, v := range a.values {
		if !a.used[i] && v.Type().AssignableTo(pt) {
			a.used[i] = true
			return v, true
		}
	}
	return reflect.Value{}, false
}

// fillMethodArgs fills the method arguments using type matching
func (p *parseContext) fillMethodArgs(
	rs *requestScope,
	in []reflect.Value,
	method *reflect.Method,
	availableArgs *availableArgs,
) error {
	for i := 1; i < method.Type.NumIn(); i++ {
		argType := method.Type.In(i)

		if arg, found := availableArgs.take(argType); found {
			in[i] = arg
			continue
		}

		if rs != nil {
			val, ok, err := rs.get(argType)
			if err != nil {
				return fmt.Errorf("method %s: %w", formatMethod(method), err)
			}
			if ok {
				in[i] = val
				continue
			}
		}

		// If not found in available args, try the registry
		val, ok, err := p.args.getArg(argType)
		if err != nil {
			return fmt.Errorf("method %s: %w", formatMethod(method), err)
		}
		if !ok {
			return fmt.Errorf("method %s requires argument of type %s, but not found",
				formatMethod(method), argType.String())
		}
		in[i] = val
	}
	return nil
}

// checkMethodArgs reports a parameter of method on pn that more than one
// request arg or registration could fill. It models callMethodWith by
// type, ahead of any call: each provided value fills one parameter, an
// exact type before an exactOnly one before an assignable one, in order;
// the rest go to pn's request args, nearest first, and only then to the
// registry. A parameter nothing fills is not reported; that stays a
// request-time error.
func (p *parseContext) checkMethodArgs(pn *PageNode, method *reflect.Method, provided, exactOnly []reflect.Type) error {
	unused := append(slices.Clip(provided), reflect.TypeFor[*PageNode](), reflect.TypeFor[PageNode]())
	unusedExact := slices.Clone(exactOnly)
	for i := 1; i < method.Type.NumIn(); i++ {
		argType := method.Type.In(i)
		if j := slices.Index(unused, argType); j >= 0 {
			unused = slices.Delete(unused, j, j+1)
			continue
		}
		if j := slices.Index(unusedExact, argType); j >= 0 {
			unusedExact = slices.Delete(unusedExact, j, j+1)
			continue
		}
		if j := slices.IndexFunc(unused, func(t reflect.Type) bool { return t.AssignableTo(argType) }); j >= 0 {
			unused = slices.Delete(unused, j, j+1)
			continue
		}
		a, _, err := requestArgFor(pn.requestArgs, argType)
		if err != nil {
			return fmt.Errorf("page %s: method %s: %w", pn.Name, formatMethod(method), err)
		}
		if a != nil {
			continue
		}
		if _, _, err := p.args.getArg(argType); err != nil {
			return fmt.Errorf("page %s: method %s: %w", pn.Name, formatMethod(method), err)
		}
	}
	return nil
}

// callComponentMethod calls a component method with Props' results as
// args, and the per-request values offered at their exact declared types.
func (p *parseContext) callComponentMethod(rs *requestScope, pn *PageNode, method *reflect.Method,
	props, requestValues []reflect.Value,
) (component, error) {
	results, err := p.callMethodWith(rs, pn, method, props, requestValues)
	if err != nil {
		return nil, fmt.Errorf("error calling component method %s: %w", formatMethod(method), err)
	}
	if len(results) != 1 {
		return nil, fmt.Errorf("method %s must return a single result, got %d", formatMethod(method), len(results))
	}
	comp, ok := results[0].Interface().(component)
	if !ok {
		return nil, fmt.Errorf("method %s does not return value of type component", formatMethod(method))
	}
	return comp, nil
}

func (p *parseContext) urlFor(v any) (string, error) {
	node, err := p.findPageNode(v)
	if err != nil {
		return "", err
	}
	return p.fullRoute(node), nil
}

func (p *parseContext) findPageNode(v any) (*PageNode, error) {
	if v == nil {
		return nil, fmt.Errorf("URLFor: page argument is nil")
	}

	// Handle Ref type for dynamic page references
	if ref, ok := v.(Ref); ok {
		return p.findPageNodeByRef(string(ref))
	}

	// Handle predicate function for custom matching
	if f, ok := v.(func(*PageNode) bool); ok {
		for node := range p.root.All() {
			if f(node) {
				return node, nil
			}
		}
		return nil, fmt.Errorf("no page matched the provided predicate function")
	}

	// Handle static type reference
	ptv := pointerType(reflect.TypeOf(v))
	matches := p.pageIndex().byType[ptv]
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no page node found for type %s", ptv.String())
	case 1:
		return matches[0], nil
	default:
		routes := make([]string, len(matches))
		for i, m := range matches {
			routes[i] = m.FullRoute()
		}
		return nil, fmt.Errorf(
			"ambiguous: type %s matches %d nodes: %s; "+
				"disambiguate with []any{ParentType{}, %s{}} chain (recommended), "+
				"Ref(\"Parent.Field\") for cross-package, or a func(*PageNode) bool predicate",
			ptv.String(), len(matches), strings.Join(routes, ", "), ptv.Elem().Name())
	}
}

// resolveParts walks a parsed []any (or a single-element list synthesized
// from a bare page argument) and returns the final URL pattern.
//
// The slice is split into two phases by the first string element:
//
//  1. Chain prefix — every leading non-string element is a chain step.
//     The first step is resolved via findPageNode (accepts any
//     page-identifier form: typed value, Ref, predicate). Each
//     subsequent step must be a typed value, descended from the
//     previous node by child type. The pattern is the last node's
//     FullRoute.
//
//  2. String suffix — once the first string appears, everything from
//     that point on is concatenated to the pattern as a literal URL
//     fragment ("?q={q}", "&extra=1", "/sub/{x}", etc.). Typed values
//     are NOT allowed after a string fragment; this would be ambiguous
//     (is the typed value a chain step continuation or a new lookup?)
//     and we reject it explicitly.
//
// This is the only entry point that knows about the slice form's
// internal grammar. URLFor itself just dispatches here.
func (p *parseContext) resolveParts(parts []any) (string, error) {
	if len(parts) == 0 {
		return "", nil
	}

	// Phase 1: collect chain-step prefix.
	chainEnd := len(parts)
	for i, part := range parts {
		if _, isString := part.(string); isString {
			chainEnd = i
			break
		}
	}
	chain := parts[:chainEnd]
	fragments := parts[chainEnd:]

	var pattern string
	if len(chain) > 0 {
		node, err := p.resolveChain(chain)
		if err != nil {
			return "", err
		}
		// When the chain is the whole specification, resolve a subtree
		// container to its index child so the URL carries the canonical
		// trailing slash. If string fragments follow, the caller is
		// building the path explicitly (e.g. appending "/{$}"), so leave
		// the container's own route untouched to avoid doubling it.
		if len(fragments) == 0 {
			node = node.urlTarget()
		}
		pattern = p.fullRoute(node)
	}

	// Phase 2: append string fragments. Reject typed values mixed in.
	for i, part := range fragments {
		s, isString := part.(string)
		if !isString {
			return "", fmt.Errorf(
				"URLFor: typed value at slice position %d follows a string fragment; "+
					"chain steps must all come before any string fragment in []any composition",
				chainEnd+i)
		}
		pattern += s
	}
	return pattern, nil
}

// resolveChain resolves a sequence of page identifiers to a single
// PageNode by walking down the page tree. The first step is resolved
// against the whole tree; subsequent steps must be typed values and
// are matched against the previous node's children by type.
func (p *parseContext) resolveChain(steps []any) (*PageNode, error) {
	node, err := p.findPageNode(steps[0])
	if err != nil {
		return nil, err
	}
	for i, step := range steps[1:] {
		// Subsequent chain steps must be plain typed values — Refs
		// and predicates only make sense at the top-level lookup.
		if step == nil {
			return nil, fmt.Errorf("URLFor: chain step %d is nil", i+1)
		}
		if _, isRef := step.(Ref); isRef {
			return nil, fmt.Errorf(
				"URLFor: chain step %d is a Ref; Ref is only valid as the first chain step "+
					"(use Ref(\"Parent.Field\") for qualified lookup instead)",
				i+1)
		}
		if _, isPred := step.(func(*PageNode) bool); isPred {
			return nil, fmt.Errorf(
				"URLFor: chain step %d is a predicate; predicates are only valid as the first chain step",
				i+1)
		}
		next, err := p.descendByType(node, step)
		if err != nil {
			return nil, err
		}
		node = next
	}
	return node, nil
}

// descendByType finds the unique child of parent whose value type
// matches step's pointer-normalised type. Errors with the available
// children listed if zero or more than one match.
func (p *parseContext) descendByType(parent *PageNode, step any) (*PageNode, error) {
	want := pointerType(reflect.TypeOf(step))
	var matches []*PageNode
	for _, c := range parent.Children {
		if pointerType(c.Value.Type()) == want {
			matches = append(matches, c)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		names := make([]string, len(parent.Children))
		for i, c := range parent.Children {
			names[i] = fmt.Sprintf("%s (%s)", c.Name, c.Value.Type().String())
		}
		return nil, fmt.Errorf(
			"URLFor chain: parent %s has no child of type %s; available children: %s",
			parent.Name, want.String(), strings.Join(names, ", "))
	default:
		fields := make([]string, len(matches))
		for i, m := range matches {
			fields[i] = m.Name
		}
		return nil, fmt.Errorf(
			"URLFor chain: parent %s has multiple children of type %s: %s; "+
				"use Ref(%q) with the specific field name to pick one",
			parent.Name, want.String(), strings.Join(fields, ", "),
			parent.Name+"."+fields[0])
	}
}

// findPageNodeByRef finds a page node by name, qualified path, or
// route from a Ref string.
//
// Forms recognised, in order:
//   - "/route" — full route match (e.g. "/components/{slug}")
//   - "Parent.Field" or "Grand.Parent.Field" — qualified path; walks
//     down by PageNode.Name from an anchor segment found at the top
//     level. Use this when the same page name appears under multiple
//     parents and you need to disambiguate, or when the parent's type
//     isn't importable from the caller's package.
//   - "Name" — single name; matches the first node whose Name equals
//     this string (top-down walk order).
func (p *parseContext) findPageNodeByRef(ref string) (*PageNode, error) {
	if strings.HasPrefix(ref, "/") {
		if node := p.pageIndex().byRoute[ref]; node != nil {
			return node, nil
		}
		return nil, fmt.Errorf("no page found with route %q", ref)
	}

	if strings.Contains(ref, ".") {
		return p.findPageNodeByQualifiedRef(ref)
	}

	// Match by page name: the first node in walk order.
	if nodes := p.pageIndex().byName[ref]; len(nodes) > 0 {
		return nodes[0], nil
	}
	return nil, fmt.Errorf("no page found with name %q", ref)
}

// findPageNodeByQualifiedRef resolves a dotted Ref like
// "Parent.Field" or "Grand.Parent.Field" by anchoring on the first
// segment (matched against the root or any top-level child by Name)
// and walking down through subsequent segments by child Name.
//
// Errors list available siblings at the level the walk failed, so
// renaming a field surfaces "available: Index, Detail" instead of a
// silent 404.
func (p *parseContext) findPageNodeByQualifiedRef(ref string) (*PageNode, error) {
	// Segments are cut off one at a time rather than split up front, so a
	// resolve allocates nothing.
	anchor, rest, hasRest := strings.Cut(ref, ".")
	if anchor == "" {
		return nil, fmt.Errorf("Ref: empty qualified path %q", ref)
	}

	// Anchor: match the first segment by Name. Prefer a top-level match
	// (the root or its direct children) so existing "Parent.Field" refs
	// resolve exactly as before and "Root.Foo" works explicitly.
	var current *PageNode
	if p.root.Name == anchor {
		current = p.root
	} else {
		for _, c := range p.root.Children {
			if c.Name == anchor {
				current = c
				break
			}
		}
	}
	// Otherwise accept a uniquely-named anchor anywhere in the tree, so a
	// Ref needn't name the structural wrappers above its target (e.g.
	// "Receptionist.Patients" resolves without the authed-subtree segment).
	// More than one match is ambiguous — error rather than silently pick.
	if current == nil {
		matches := p.pageIndex().byName[anchor]
		switch len(matches) {
		case 1:
			current = matches[0]
		case 0:
			return nil, fmt.Errorf(
				"Ref %q: anchor %q not found in the page tree", ref, anchor)
		default:
			routes := make([]string, len(matches))
			for i, m := range matches {
				routes[i] = m.FullRoute()
			}
			return nil, fmt.Errorf(
				"Ref %q: anchor %q is ambiguous — it names %d nodes (%s); "+
					"qualify it with a parent segment",
				ref, anchor, len(matches), strings.Join(routes, ", "))
		}
	}

	// Walk down: each subsequent segment must match a child Name.
	for i := 1; hasRest; i++ {
		var name string
		name, rest, hasRest = strings.Cut(rest, ".")
		var next *PageNode
		for _, c := range current.Children {
			if c.Name == name {
				next = c
				break
			}
		}
		if next == nil {
			childNames := make([]string, len(current.Children))
			for j, c := range current.Children {
				childNames[j] = c.Name
			}
			return nil, fmt.Errorf(
				"Ref %q: segment %d (%q) not found as child of %q; available children: %s",
				ref, i, name, current.Name, strings.Join(childNames, ", "))
		}
		current = next
	}
	return current, nil
}

// cacheRouteSegments parses a mounted route and caches its segments.
// Only Mount adds to the cache, once per route, so it stays bounded by
// the page tree: URLFor templates composed at request time, such as
// []any{page, "?" + v.Encode()}, can be distinct per request and are
// never cached.
func (p *parseContext) cacheRouteSegments(route string) ([]segment, error) {
	segments, err := parseSegments(route)
	if err != nil {
		return nil, err
	}
	p.segmentCacheMu.Lock()
	p.segmentCache[route] = segments
	p.segmentCacheMu.Unlock()
	return segments, nil
}

// segmentsFor returns a pattern's segments: a copy of the cached segments
// of a mounted route, so callers can fill them in, or else freshly parsed.
func (p *parseContext) segmentsFor(pattern string) ([]segment, error) {
	p.segmentCacheMu.RLock()
	cached, ok := p.segmentCache[pattern]
	p.segmentCacheMu.RUnlock()
	if !ok {
		return parseSegments(pattern)
	}
	result := make([]segment, len(cached))
	copy(result, cached)
	return result, nil
}

func parseTag(route string) (method, path, title string) {
	method = methodAll
	parts := strings.Fields(route)
	if len(parts) == 0 {
		path = "/"
		return
	}
	if len(parts) == 1 {
		path = parts[0]
		return
	}
	method = strings.ToUpper(parts[0])
	if slices.Contains(validMethod, strings.ToUpper(method)) {
		path = parts[1]
		title = strings.Join(parts[2:], " ")
	} else {
		method = methodAll
		path = parts[0]
		title = strings.Join(parts[1:], " ")
	}
	return
}

const methodAll = "ALL"

var validMethod = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodConnect,
	http.MethodOptions,
	http.MethodTrace,
	methodAll,
}

// checkParamNames reports a path parameter name used twice along one
// route, at a single level (/a/{id}/b/{id}) or at two (a group at
// /{id} holding a page at /{id}). ServeMux would panic registering the
// composed pattern; this names both routes instead. seen maps each name
// declared above node to the route that declared it.
func checkParamNames(node *PageNode, seen map[string]string) error {
	segs, err := parseSegments(node.Route)
	if err != nil {
		return err
	}
	own, cloned := seen, false
	for _, s := range segs {
		if !s.param {
			continue
		}
		if prev, ok := own[s.name]; ok {
			return fmt.Errorf("route %s: path parameter {%s} is already declared by %s; "+
				"a name may appear only once along a path. Name each parameter after its record, "+
				"such as {jobID} and {stepID}",
				node.FullRoute(), s.name, prev)
		}
		if !cloned {
			own, cloned = make(map[string]string, len(seen)+1), true
			maps.Copy(own, seen)
		}
		own[s.name] = node.FullRoute()
	}
	for _, c := range node.Children {
		if err := checkParamNames(c, own); err != nil {
			return err
		}
	}
	return nil
}
