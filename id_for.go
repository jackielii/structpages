package structpages

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ID generates a raw HTML ID for a component method (without "#" prefix).
// Use this for HTML id attributes.
//
// Parameters:
//   - ctx: Context containing parseContext (required for method expressions and Ref)
//   - v: One of:
//   - Method expression (p.UserList) - generates ID from page and method name
//   - Ref type (structpages.Ref("PageName.MethodName")) - looks up page/method dynamically
//   - Plain string ("my-custom-id") - returned as-is
//
// Example:
//
//	<div id={ structpages.ID(ctx, p.UserList) }>
//	// → <div id="team-management-view-user-list">  (page-path prefix)
//
//	<div id={ structpages.ID(ctx, dashboard.StatsWidget) }>
//	// → <div id="dashboard-stats-widget">  (PACKAGE prefix — see below)
//
//	<div id={ structpages.ID(ctx, "my-custom-id") }>
//	// → <div id="my-custom-id">
//
// Prefer ID over hardcoding an id string — and that matters most for a
// standalone (shared) function component. A method id is prefixed by its page's
// path; a standalone function has no page position, so it is prefixed by its
// PACKAGE name instead ("dashboard-stats-widget", not "stats-widget"). That
// package prefix is the point: it makes the id globally unique, so two packages
// can each expose a "Mount"/"Widget" component without their ids colliding. When
// you give a shared element a render-target identity this way — e.g. a singleton
// overlay slot's id = ID(ctx, overlay.Mount) — RenderTarget.Is(overlay.Mount)
// matches it exactly (see [RenderTarget]), and the pairing stays correct
// without anyone depending on the id's internal format. Hardcoding the string
// forfeits both the uniqueness guarantee and that ID/Is symmetry.
//
// Returns an error if parseContext is not found in the provided context.
func ID(ctx context.Context, v any) (string, error) {
	// Extract parseContext - REQUIRED
	pc := pcCtx.Value(ctx)
	if pc == nil {
		return "", errors.New("parseContext not found in context - ID must be called within a page handler or template")
	}

	return idFor(pc, currentPageCtx.Value(ctx), v, true)
}

// IDTarget generates a CSS selector (with "#" prefix) for a component method.
// Use this for HTMX hx-target attributes.
//
// Parameters:
//
//   - ctx: Context containing parseContext (required for method expressions and Ref)
//   - v: One of:
//   - Method expression (p.UserList) - generates selector from page and method name
//   - Ref type (structpages.Ref("PageName.MethodName")) - looks up page/method dynamically
//   - string ("body" or "#my-custom-id") - returned as-is
//
// Example:
//
//	<button hx-target={ structpages.IDTarget(ctx, p.UserList) }>
//	// → <button hx-target="#team-management-view-user-list">
//
//	<button hx-target={ structpages.IDTarget(ctx, UserStatsWidget) }>
//	// → <button hx-target="#user-stats-widget"> (no page prefix for standalone functions)
//
//	<button hx-target={ structpages.IDTarget(ctx, "body") }>
//	// → <button hx-target="body">
//
// Returns an error if parseContext is not found in the provided context.
func IDTarget(ctx context.Context, v any) (string, error) {
	// Extract parseContext - REQUIRED
	pc := pcCtx.Value(ctx)
	if pc == nil {
		return "", errors.New("parseContext not found in context - IDTarget must be called within a page handler or template")
	}

	return idFor(pc, currentPageCtx.Value(ctx), v, false)
}

// idFor generates the ID string based on the provided value
// (method expression, Ref, plain string, or standalone function).
//
// When currentPage is non-nil and the method expression's receiver
// type matches the current page's type, the id is derived from the
// current page's field Name. This guarantees self-render produces
// the right id when the same struct type is mounted under multiple
// parents with different field names (topologies C and D from the
// design discussion). When currentPage is nil or the receiver type
// doesn't match, the resolver falls back to a global tree lookup —
// matches the existing behavior used by sp.ID / sp.IDTarget and
// cross-page renders.
func idFor(pc *parseContext, currentPage *PageNode, v any, rawID bool) (string, error) {
	methodExpr := v

	// Handle Ref type for dynamic method references
	if ref, ok := methodExpr.(Ref); ok {
		return idForRef(pc, string(ref), rawID)
	}

	// Handle []any chain form: typed chain steps + trailing method spec.
	// Parallels URLFor's []any{Parent{}, Leaf{}, "?frag"} composition,
	// but the trailing element is a method name string or a method
	// expression whose receiver type is the chain leaf.
	if parts, ok := methodExpr.([]any); ok {
		return idForChain(pc, currentPage, parts, rawID)
	}

	// Handle plain string as literal ID - return as-is
	if str, ok := methodExpr.(string); ok {
		return str, nil
	}

	// Validate that we have a method expression (function) before extracting method info
	rv := reflect.ValueOf(methodExpr)
	if rv.Kind() != reflect.Func {
		return "", fmt.Errorf("unsupported type %T: expected method expression, Ref, or string", methodExpr)
	}

	// Extract all method info (handles methods and standalone functions)
	info, err := extractMethodInfo(methodExpr)
	if err != nil {
		return "", err
	}

	// Standalone functions are shared components with no tree position;
	// they are prefixed by their package name instead of a page path.
	if info.isFunction {
		return pc.functionID(info, rawID), nil
	}

	pn, err := resolvePageForMethod(pc, currentPage, info)
	if err != nil {
		return "", fmt.Errorf("cannot find page for method expression: %w", err)
	}
	return pc.componentID(pn, info.methodName, rawID), nil
}

// idForChain resolves the []any composition form for ID/IDTarget.
// The trailing element is the method spec:
//
//   - string — used as the method name on the chain leaf's type.
//   - method expression / method value — its receiver type IS the
//     chain leaf, and its name supplies the method. If the prior
//     chain step's type matches the receiver type, the method
//     expression's implicit leaf is collapsed (no duplicate descend).
//
// Leading typed values form the chain steps, resolved by the same
// rules URLFor's chain form uses (first step by type lookup,
// subsequent steps by child-type descent).
func idForChain(pc *parseContext, currentPage *PageNode, parts []any, rawID bool) (string, error) {
	if len(parts) == 0 {
		return "", errors.New("ID: empty []any chain")
	}
	last := parts[len(parts)-1]
	// Cap the capacity so appending the method expression's receiver step
	// below copies instead of overwriting the caller's last element.
	chainSteps := parts[: len(parts)-1 : len(parts)-1]

	var methodName string
	var fromMethodExpr *methodInfo

	switch t := last.(type) {
	case string:
		if t == "" {
			return "", errors.New("ID: empty method name in []any chain")
		}
		methodName = t
	case nil:
		return "", errors.New("ID: nil trailing element in []any chain")
	default:
		rv := reflect.ValueOf(last)
		if rv.Kind() != reflect.Func {
			return "", fmt.Errorf(
				"ID: trailing element of []any chain must be a method name string or method expression, got %T",
				last)
		}
		info, err := extractMethodInfo(last)
		if err != nil {
			return "", fmt.Errorf("ID: invalid method expression in chain: %w", err)
		}
		if info.isFunction {
			return "", errors.New("ID: trailing element is a standalone function; " +
				"chain form expects a method expression bound to a page type")
		}
		fromMethodExpr = info
		methodName = info.methodName
	}

	// When the trailing element is a method expression, its receiver
	// type is an implicit final chain step. Append it unless the
	// caller already wrote the type explicitly (e.g.,
	// []any{Parent{}, Leaf{}, leafPage.Method} where Leaf{} and
	// leafPage agree — collapse to a single descend rather than
	// double-stepping).
	if fromMethodExpr != nil {
		recv := fromMethodExpr.receiverType
		recvElem := recv
		if recvElem.Kind() == reflect.Pointer {
			recvElem = recvElem.Elem()
		}
		duplicate := false
		if n := len(chainSteps); n > 0 {
			lastStepType := reflect.TypeOf(chainSteps[n-1])
			if pointerType(lastStepType) == pointerType(recv) {
				duplicate = true
			}
		}
		if !duplicate {
			chainSteps = append(chainSteps, reflect.New(recvElem).Elem().Interface())
		}
	}

	if len(chainSteps) == 0 {
		return "", errors.New("ID: []any chain has no page context; " +
			"provide at least one typed chain step or use a method expression")
	}

	leaf, err := pc.resolveChain(chainSteps)
	if err != nil {
		return "", fmt.Errorf("ID: %w", err)
	}

	// Self-render override: if the resolved leaf type matches the
	// current page's type, prefer the current page's field name.
	// This mirrors the bare method-expression behavior from idFor.
	if currentPage != nil && pointerType(currentPage.Value.Type()) == pointerType(leaf.Value.Type()) {
		leaf = currentPage
	}

	leafType := pointerType(leaf.Value.Type())
	if _, ok := leafType.MethodByName(methodName); !ok {
		return "", fmt.Errorf("ID: method %q not found on chain leaf type %s",
			methodName, leafType.Elem().Name())
	}

	return pc.componentID(leaf, methodName, rawID), nil
}

// resolvePageForMethod picks the PageNode whose Name supplies the
// id prefix. It prefers the currentPage when its receiver type
// matches the method expression — that way a page rendering its
// own template gets the id for *its* mount, not whichever match
// tree-walk encounters first.
//
// For cross-page calls (no current page, or its type doesn't
// match), the resolver collects every mount of the receiver type.
// Identical mount field names produce identical ids and are
// silently collapsed (e.g. an entryPage mounted under three
// section roots all named "EntryDetail" — the user explicitly
// chose this shape). Divergent field names produce different ids;
// the resolver refuses to silently pick one and surfaces a
// disambiguation error instead.
func resolvePageForMethod(pc *parseContext, currentPage *PageNode, info *methodInfo) (*PageNode, error) {
	if currentPage != nil && pc.pageNodeMatchesMethod(currentPage, info) {
		return currentPage, nil
	}
	matches := pc.collectPageNodesForMethod(info)
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no page node found for type %s", info.receiverString())
	case 1:
		return matches[0], nil
	}
	first := matches[0]
	firstID := pc.componentID(first, info.methodName, true)
	allSameID := true
	for _, m := range matches[1:] {
		if pc.componentID(m, info.methodName, true) != firstID {
			allSameID = false
			break
		}
	}
	if allSameID {
		return first, nil
	}
	// Build a useful error: list each distinct (mount, id) pair.
	type opt struct {
		name, route, id string
	}
	seen := map[string]bool{}
	var opts []opt
	for _, m := range matches {
		id := pc.componentID(m, info.methodName, true)
		if seen[id] {
			continue
		}
		seen[id] = true
		opts = append(opts, opt{
			name:  m.Name,
			route: m.FullRoute(),
			id:    id,
		})
	}
	descs := make([]string, len(opts))
	for i, o := range opts {
		descs[i] = fmt.Sprintf("%s at %s → %q", o.name, o.route, o.id)
	}
	return nil, fmt.Errorf(
		"ID: type %s is mounted under multiple fields producing different ids: %s; "+
			"disambiguate with the []any chain form, a Ref, or move the slot to a "+
			"standalone function",
		first.Value.Type().String(), strings.Join(descs, "; "))
}

// collectPageNodesForMethod returns every PageNode whose value type
// matches info's receiver, in walk order. For bound method values
// (isBound), it additionally verifies the method exists on the type —
// matching the historical behavior of findPageNodeByTypeName. For unbound
// method expressions, the caller has already vouched for the method by
// writing the expression, so we trust it.
//
// Both come from the page index rather than a tree scan: an unbound
// receiver is an exact type, and a bound one, matched by package path
// and generic base name, is filtered from the nodes having the method,
// once per method value. The result is shared; callers must not modify
// it.
func (p *parseContext) collectPageNodesForMethod(info *methodInfo) []*PageNode {
	idx := p.pageIndex()
	if !info.isBound {
		return idx.byType[pointerType(info.receiverType)]
	}
	if cached, ok := p.boundMatches.Load(info); ok {
		return cached.([]*PageNode)
	}
	var out []*PageNode
	for _, node := range idx.byMethod[info.methodName] {
		if info.receiverIs(node.Value.Type()) {
			out = append(out, node)
		}
	}
	p.boundMatches.Store(info, out)
	return out
}

// pageNodeMatchesMethod reports whether pn's value type is the
// receiver type for info and has its method.
func (p *parseContext) pageNodeMatchesMethod(pn *PageNode, info *methodInfo) bool {
	if pn == nil {
		return false
	}
	nodeType := pn.Value.Type()
	if !info.receiverIs(nodeType) {
		return false
	}
	// Confirm the method exists on this type.
	return p.hasMethod(pointerType(nodeType), info.methodName)
}

// idForRef handles dynamic method references using the Ref type.
// It supports both qualified references (PageName.MethodName) and simple method names.
func idForRef(pc *parseContext, ref string, rawID bool) (string, error) {
	var pageName, methodName string

	// Check if qualified reference (PageName.MethodName)
	if idx := strings.Index(ref, "."); idx != -1 {
		pageName = ref[:idx]
		methodName = ref[idx+1:]
	} else {
		// Simple method name - find which page(s) have it
		methodName = ref
		matches := findPagesWithMethod(pc, methodName)

		if len(matches) == 0 {
			return "", fmt.Errorf("method %q not found on any page", methodName)
		}
		if len(matches) > 1 {
			names := make([]string, len(matches))
			for i, m := range matches {
				names[i] = m.Name
			}
			return "", fmt.Errorf("method %q found on multiple pages: %s. Use qualified name like %q",
				methodName, strings.Join(names, ", "), names[0]+"."+methodName)
		}
		pageName = matches[0].Name
	}

	// Find the page(s) carrying this name. Names are no longer globally
	// unique (e.g. two embedded types with the same name under different
	// parents), so collect every match and refuse to guess when more than
	// one carries the method.
	named := pc.pageIndex().byName[pageName]
	var withMethod []*PageNode
	for _, node := range named {
		if _, found := node.Value.Type().MethodByName(methodName); found {
			withMethod = append(withMethod, node)
		}
	}
	if len(named) == 0 {
		return "", fmt.Errorf("no page found with name %q", pageName)
	}
	if len(withMethod) == 0 {
		return "", fmt.Errorf("method %q not found on page %q", methodName, pageName)
	}
	if len(withMethod) > 1 {
		descs := make([]string, len(withMethod))
		for i, m := range withMethod {
			descs[i] = fmt.Sprintf("%s → %q", m.FullRoute(), pc.componentID(m, methodName, true))
		}
		return "", fmt.Errorf(
			"Ref %q is ambiguous: name %q is mounted at multiple routes: %s; "+
				"disambiguate with the []any chain form or move the slot to a standalone function",
			ref, pageName, strings.Join(descs, ", "))
	}

	return pc.componentID(withMethod[0], methodName, rawID), nil
}

// findPagesWithMethod finds all pages that have a method with the given name.
func findPagesWithMethod(pc *parseContext, methodName string) []*PageNode {
	return pc.pageIndex().byMethod[methodName]
}

// assignIDPaths populates idPath on every node in the tree: the
// kebab-cased field-name path from the root (root excluded) down to the
// node; for the root itself it is the root's own kebab name.
func (p *parseContext) assignIDPaths() {
	for node := range p.root.All() {
		node.idPath = idPathFor(node)
	}
}

// idPathFor builds the kebab-cased field-name path from the root
// (exclusive) down to node. The root node itself has no ancestors, so
// it falls back to its own kebab name.
func idPathFor(node *PageNode) []string {
	var segs []string
	for n := node; n != nil && n.Parent != nil; n = n.Parent {
		segs = append(segs, camelToKebab(n.Name))
	}
	if len(segs) == 0 {
		return []string{camelToKebab(node.Name)}
	}
	slices.Reverse(segs)
	return segs
}

// idFunc builds a page component's element id from its id path: the
// kebab-cased field names from the root to the page, then the kebab-cased
// method ("jobs", "job", "detail", "summary").
type idFunc func(path []string) string

// defaultID is the page's field name, a hash of the page's path and the
// method: "detail-1a2b3c-summary". The hash covers the page alone, so a
// page's components share it.
func defaultID(path []string) string {
	page, method := path[:len(path)-1], path[len(path)-1]
	return page[len(page)-1] + "-" + pathHash(page) + "-" + method
}

// validID reports why id can't be an element id WithIDFunc's function
// returns, or "" when it can: it must start with a letter, so "#"+id is a
// CSS selector, be of letters, digits, '-' and '_', and neither end with
// '-' nor hold "--", which Key uses as its separator. Letters and digits
// of any script count, as in CSS identifiers.
func validID(id string) string {
	switch {
	case id == "":
		return "is empty"
	case strings.HasSuffix(id, "-"):
		return "ends with '-'"
	case strings.Contains(id, keySep):
		return "contains " + strconv.Quote(keySep) + ", Key's separator"
	}
	for i, r := range id {
		if i == 0 && !unicode.IsLetter(r) {
			return "doesn't start with a letter, so \"#\"+id isn't a CSS selector"
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return "contains " + strconv.QuoteRune(r) + "; use letters, digits, '-' and '_'"
		}
	}
	return ""
}

// pathHash returns the first 6 hex characters (24 bits) of the SHA-256
// of a node's id path: what tells apart two default ids with the same
// field name and method. It depends on the node's own path alone,
// so it doesn't change when other pages are added or removed.
func pathHash(path []string) string {
	sum := sha256.Sum256([]byte(strings.Join(path, "/")))
	return hex.EncodeToString(sum[:])[:6]
}

// indexComponents builds the component id index (buildComponentIndex)
// and reports what makes it unusable: an id WithIDFunc's function returns
// that validID rejects, or two distinct (node, component method) pairs
// with the same id. Each component's id is computed once, so what is
// checked is what is served. Default ids collide only on a hash collision
// between two pages sharing a field name and method; they aren't run
// through validID, so field names of any form keep mounting as before.
func (p *parseContext) indexComponents() error {
	var err error
	p.componentIndexOnce.Do(func() { err = p.fillComponentIndex() })
	return err
}

func (p *parseContext) fillComponentIndex() error {
	p.componentIndex = make(map[string]componentRef)
	p.componentIDs = make(map[componentRef]componentIDs)
	if p.root == nil {
		return nil
	}
	custom := p.ids != nil
	for pn := range p.root.All() {
		for name := range pn.Components {
			ref := componentRef{page: pn, method: name}
			raw := p.buildComponentID(pn, name, true)
			if why := validID(raw); custom && why != "" {
				return fmt.Errorf("element id %q of %s.%s %s; check WithIDFunc's function",
					raw, pn.FullRoute(), name, why)
			}
			if prev, ok := p.componentIndex[raw]; ok && prev != ref {
				hint := "rename a mount field or method to disambiguate"
				if custom {
					hint = "make WithIDFunc's function tell them apart, or rename a mount field or method"
				}
				return fmt.Errorf("element id %q is produced by both %s.%s and %s.%s; %s",
					raw, prev.page.FullRoute(), prev.method, pn.FullRoute(), name, hint)
			}
			p.componentIndex[raw] = ref
			p.componentIDs[ref] = componentIDs{raw: raw, target: "#" + raw}
		}
	}
	return nil
}

// componentID constructs the HTML id string for a method on node: the
// node's field name, a hash of its field-name path and the kebab-cased
// method ("detail-1a2b3c-summary"), or what WithIDFunc's function builds.
// A nil node yields the bare method name.
func (p *parseContext) componentID(node *PageNode, methodName string, rawID bool) string {
	p.buildComponentIndex()
	if ids, ok := p.componentIDs[componentRef{page: node, method: methodName}]; ok {
		if rawID {
			return ids.raw
		}
		return ids.target
	}
	return p.buildComponentID(node, methodName, rawID)
}

// buildComponentID computes componentID without the cache.
func (p *parseContext) buildComponentID(node *PageNode, methodName string, rawID bool) string {
	if node == nil {
		return p.idFromPrefix(nil, methodName, rawID)
	}
	ids := p.ids
	if ids == nil {
		ids = defaultID
	}
	path := append(slices.Clip(node.idPath), camelToKebab(methodName))
	id := ids(path)
	if !rawID {
		id = "#" + id
	}
	return id
}

// functionID constructs the HTML id for a standalone function component.
// Standalone functions are shared across pages and have no tree position,
// so they are prefixed by their (short) package name to keep ids from two
// same-named functions in different packages distinct.
//
// The id is computed once per function and cached on info.
func (p *parseContext) functionID(info *methodInfo, rawID bool) string {
	info.fnIDsOnce.Do(func() {
		var prefix []string
		if info.packageName != "" {
			prefix = []string{camelToKebab(info.packageName)}
		}
		raw := p.idFromPrefix(prefix, info.methodName, true)
		info.fnIDs = componentIDs{raw: raw, target: "#" + raw}
	})
	if rawID {
		return info.fnIDs.raw
	}
	return info.fnIDs.target
}

// idFromPrefix joins a pre-kebabed prefix path with the kebab method
// name. An empty prefix yields the bare method name.
func (p *parseContext) idFromPrefix(prefix []string, methodName string, rawID bool) string {
	id := camelToKebab(methodName)
	if len(prefix) > 0 {
		id = strings.Join(prefix, "-") + "-" + id
	}
	if !rawID {
		id = "#" + id
	}
	return id
}
