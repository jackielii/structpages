package lint

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"
)

// NewAnalyzer returns an analyzer that validates structpages calls
// against the supplied page tree. Callers build the tree once via
// BuildTree and inject it into every Pass through this factory.
func NewAnalyzer(tree *PageTree) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: "structpageslint",
		Doc: "checks structpages.URLFor / ID / IDTarget / Key / KeyTarget / Within / Ref / RenderTarget.Is calls " +
			"against the page tree, " +
			"flags route string literals that should use URLFor, Mount calls serving htmx templates " +
			"without a target selector, pages rendering regions with another page's component id, " +
			"instance ids built by appending to a generated id instead of with Key / KeyTarget, " +
			"and generic {id} path parameters",
		Run: func(pass *analysis.Pass) (any, error) {
			run(pass, tree)
			return nil, nil
		},
	}
}

// Check runs the analyzer over one package that Load returned, handing
// each diagnostic to report. A type-checked package gets every check. A
// package Load parsed without types, one that doesn't depend on
// structpages, gets the route-literal check, the only one that can fire
// there: nothing else in it can name a page.
func Check(a *analysis.Analyzer, tree *PageTree, pkg *packages.Package, report func(analysis.Diagnostic)) error {
	if len(pkg.Syntax) == 0 {
		return nil
	}
	if pkg.Types == nil || pkg.TypesInfo == nil {
		pass := &analysis.Pass{Analyzer: a, Fset: pkg.Fset, Files: pkg.Syntax, Report: report}
		ctx := &checkCtx{pass: pass, tree: tree, roots: tree.rootsFor(pkg.PkgPath),
			dm: newDirectiveMap(pkg.Fset, pkg.Syntax)}
		checkRouteLiterals(ctx)
		return nil
	}
	pass := &analysis.Pass{
		Analyzer:   a,
		Fset:       pkg.Fset,
		Files:      pkg.Syntax,
		OtherFiles: pkg.OtherFiles,
		Pkg:        pkg.Types,
		TypesInfo:  pkg.TypesInfo,
		Report:     report,
		ResultOf:   map[*analysis.Analyzer]any{},
	}
	_, err := a.Run(pass)
	return err
}

// checkCtx is the shared context passed to each per-call check.
type checkCtx struct {
	pass *analysis.Pass
	tree *PageTree
	// roots are the trees that can serve this package's code (see
	// PageTree.rootsFor). Inside inSomeTree it is narrowed to one root
	// at a time, so the resolvers simply walk ctx.roots.
	roots []*PageNode
	dm    *directiveMap
	// silent suppresses diagnostic emission when true. Used by helper
	// callers (e.g. urlfor.go using resolveRefSilent) to obtain a
	// resolved node without re-reporting failures the Ref-conversion
	// visitor has already surfaced.
	silent bool
	// silenced counts reports dropped because silent was set, so a
	// caller can resolve quietly yet still learn whether resolution
	// would have produced a diagnostic.
	silenced int
	// refDepth is the most leading segments of a qualified Ref that
	// resolved during the current check, so inSomeTree can word a
	// failure from the tree that got furthest.
	refDepth int
	// callee names the structpages function being checked (URLFor, ID,
	// IDTarget, Key, KeyTarget or Within), so shared page-resolution
	// diagnostics name the call they came from.
	callee string
}

func run(pass *analysis.Pass, tree *PageTree) {
	dm := newDirectiveMap(pass.Fset, pass.Files)
	ctx := &checkCtx{pass: pass, tree: tree, roots: tree.rootsFor(pass.Pkg.Path()), dm: dm}
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			visitCall(ctx, call)
			return true
		})
	}
	checkRouteLiterals(ctx)
	checkRefLiterals(ctx)
	checkSelectors(ctx)
	checkKeyed(ctx)
	checkGenericParams(ctx)
}

// inSomeTree runs check against each candidate tree in turn and
// reports nothing if any tree passes it cleanly. Otherwise it reruns
// check against one tree, reporting its diagnostics: the tree that
// resolved the most leading segments of a qualified Ref, so a typo in
// the last segment is reported as such rather than as a missing anchor
// in an unrelated tree; on a tie, the preferred (first) tree.
//
// This mirrors the runtime, which resolves against the single tree
// serving the request: a test tree that stubs out a section, or mounts
// a sub-tree at "/" instead of "/orbit", doesn't make a call that is
// valid in the production tree wrong.
func (ctx *checkCtx) inSomeTree(check func()) {
	roots := ctx.roots
	if len(roots) <= 1 {
		check()
		return
	}
	defer func() { ctx.roots = roots }()
	silent, silenced := ctx.silent, ctx.silenced
	ctx.silent = true
	best, bestDepth := 0, -1
	for i, r := range roots {
		ctx.roots = []*PageNode{r}
		before := ctx.silenced
		ctx.refDepth = 0
		check()
		if ctx.silenced == before {
			ctx.silent, ctx.silenced = silent, silenced
			return
		}
		if ctx.refDepth > bestDepth {
			best, bestDepth = i, ctx.refDepth
		}
	}
	ctx.silent, ctx.silenced = silent, silenced
	ctx.roots = roots[best : best+1]
	check()
}

// visitCall identifies what kind of structpages call this is and
// checks it against the trees that can serve it.
//
// The region check is the exception: it reports a bug that occurs in
// any tree that mounts both pages involved, so it looks for one such
// tree rather than for one tree that passes (see checkRegion). The
// escape check needs no tree at all.
func visitCall(ctx *checkCtx, call *ast.CallExpr) {
	ctx.inSomeTree(func() { checkCall(ctx, call) })
	fn, args, ok := structpagesCall(ctx.pass.TypesInfo, call)
	if !ok {
		return
	}
	switch fn.Name() {
	case "ID", "IDTarget", "Key", "KeyTarget":
		checkRegion(ctx, call, args, fn.Name())
	case "URLFor":
		if len(args) > 0 {
			checkPreEscaped(ctx, call, args[1:])
		}
	}
}

// structpagesCall resolves call as a call of a structpages function or
// method and returns it with its arguments from the page argument on:
// the package functions take ctx first; the *StructPages methods
// (sp.URLFor(page, ...), sp.ID(v), sp.IDTarget(v)) don't.
func structpagesCall(info *types.Info, call *ast.CallExpr) (*types.Func, []ast.Expr, bool) {
	if info == nil {
		return nil, nil, false
	}
	fn := calleeFunc(info, call)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != structpagesPkg {
		return nil, nil, false
	}
	args := call.Args
	if sig, ok := fn.Type().(*types.Signature); !ok || sig.Recv() == nil {
		if len(args) == 0 {
			return nil, nil, false
		}
		args = args[1:]
	}
	return fn, args, true
}

// checkCall invokes the per-family check for call.
func checkCall(ctx *checkCtx, call *ast.CallExpr) {
	info := ctx.pass.TypesInfo
	if info == nil {
		return
	}
	// First: `structpages.Ref(...)` is a type conversion, not a func
	// call, so calleeFunc returns nil for it. Check that case
	// independently.
	if isRefConversion(info, call) {
		checkRefConversion(ctx, call)
		return
	}
	fn, args, ok := structpagesCall(info, call)
	if !ok {
		return
	}
	ctx.callee = fn.Name()
	switch fn.Name() {
	case "URLFor":
		checkURLFor(ctx, call, args)
	case "ID", "IDTarget":
		checkIDOrIDTarget(ctx, args, fn.Name())
	case "Key", "KeyTarget":
		// The instance key follows the component; the component
		// resolves as ID's does.
		if len(args) == 2 {
			checkIDOrIDTarget(ctx, args[:1], fn.Name())
		}
	case "Within":
		checkWithin(ctx, args)
	case "Is":
		if isRenderTargetMethod(fn) {
			checkRenderTargetIs(ctx, args)
		}
	}
}

// report emits a diagnostic unless a directive suppresses it or the
// context is in silent mode.
func (ctx *checkCtx) report(pos token.Pos, category, format string, args ...any) {
	if ctx.silent {
		ctx.silenced++
		return
	}
	if ctx.dm.suppressed(pos, category) {
		return
	}
	ctx.pass.Report(analysis.Diagnostic{
		Pos:      pos,
		Category: category,
		Message:  "[" + category + "] " + fmt.Sprintf(format, args...),
	})
}

// isRefConversion reports whether call is a type conversion of the
// form `structpages.Ref(expr)`. Type conversions show up as
// *ast.CallExpr with a non-func callee (a *types.TypeName).
func isRefConversion(info *types.Info, call *ast.CallExpr) bool {
	if info == nil || len(call.Args) != 1 {
		return false
	}
	var ident *ast.Ident
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		ident = fun
	case *ast.SelectorExpr:
		ident = fun.Sel
	default:
		return false
	}
	if ident == nil {
		return false
	}
	use, ok := info.Uses[ident]
	if !ok {
		return false
	}
	tn, ok := use.(*types.TypeName)
	if !ok {
		return false
	}
	if tn.Pkg() == nil || tn.Pkg().Path() != structpagesPkg {
		return false
	}
	return tn.Name() == "Ref"
}
