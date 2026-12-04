---
name: structpages
description: >
  Guide for building Go web applications with the structpages framework (struct-based routing + gsx + HTMX).
  Use when writing routes, pages, page groups, Props methods, handler methods (ServeHTTP), page components,
  partials, HTMX partial rendering and nested swap levels, URL and element-id generation (the gsx
  `url`/`id`/`target`/`key` filters, URLFor/ID/IDTarget/Key/KeyOf, keyed rows), RenderTarget/RenderComponent
  patterns, middleware or
  dependency injection with structpages, or running and reading structpages-lint. Also use when the user asks
  about structpages patterns, conventions, vocabulary, or debugging structpages issues. Covers templ and
  html/template users too.
---

# structpages

structpages routes HTTP requests with struct tags on top of `http.ServeMux`. A page is a struct; its
methods load data (`Props`), render (`Page`, `Content`, partials) or handle the request imperatively
(`ServeHTTP`). Type-safe URLs and element ids are built in; HTMX partial rendering is opt-in with
`WithTargetSelector` (§4).

- [reference.md](reference.md) — exact API signatures and semantics, `structpages-lint` categories.
- [examples.md](examples.md) — larger worked patterns (two-pane pages, CRUD, error handling, static assets).
- [templ.md](templ.md) — read only if the project renders with templ instead of gsx.

## Renderers

The framework treats any value with `Render(context.Context, io.Writer) error` as a component, so it is
renderer-agnostic. **gsx** (`github.com/gsxhq/gsx`) is the primary path and what every example in the
repository uses; this guide is written for it. templ and `html/template` also work (see
[templ.md](templ.md) and examples.md §10).

### gsx setup: register the filters once

structpages exposes `URLFor`, `ID`, `IDTarget`, `Key` and `KeyTarget` as ordinary functions with a leading `ctx`. Register them
as gsx pipeline filters in the project's `gsx.toml` (gsx uses the nearest `gsx.toml` walking up to the
repository root):

```toml
[filters]
url       = "github.com/jackielii/structpages.URLFor"
id        = "github.com/jackielii/structpages.ID"
target    = "github.com/jackielii/structpages.IDTarget"
key       = "github.com/jackielii/structpages.Key"
keytarget = "github.com/jackielii/structpages.KeyTarget"
```

gsx passes the render `ctx` and the piped value as the first two arguments, and the filter's error is
returned from `Render`. So `{ page |> url(params) }` is `structpages.URLFor(ctx, page, params)`,
`{ X |> id }` is `structpages.ID(ctx, X)` and `{ X |> target }` is `structpages.IDTarget(ctx, X)`.
`{ X |> key(k) }` and `{ X |> keytarget(k) }` are `structpages.Key(ctx, X, k)` and
`structpages.KeyTarget(ctx, X, k)`: the id of one instance of a component rendered per item (see Keyed
components below).

```gsx
<a href={Detail{} |> url(map[string]any{"itemId": it.ID})}>{ it.Name }</a>
<form hx-post={Add{} |> url} hx-target={Index.TodoList |> target}>…</form>
<div id={Index.TodoList |> id}><p.TodoList todos={props.Todos}/></div>
<button @click=js`openIn(@{Index.Canvas |> target})`>Open</button>
<input hx-include=f`@{Index.Filters |> target} input`/>
```

Do not write a `must()` helper or app-level `urlFor`/`idFor`/`idForTarget` wrappers: holes and filters
already accept `(T, error)` and hoist the error out of `Render`. Full rules in §3.

## Vocabulary

| Term | What it is |
|---|---|
| **page** | a route-tagged struct, a node in the route tree |
| **page group** | a page with no render of its own (no component methods, `Props` or `ServeHTTP`), only child pages; served through its `/{$}` child |
| **component** | a standalone `component Foo(...)`: mount-independent, package-prefixed id |
| **page component** | a method component `component (p Page) Foo(...)`: mount-aware, includes `Page` and `Content`. Composed inside another page component, or returned alone as a partial |
| **partial** | a page component (or component) rendered alone as an HTMX response from its page's own URL (`Content`, `UserList`); a role, not a kind. Contrast **fragment**, which has its own route |
| **key** | the identity of one instance of a component rendered per item (a row, a card), like React's `key`. In the instance's id (`key` filter); Props reads it back with `KeyOf(t)` |
| **Props method** | `Props(...)`: loads data through DI and returns the **props** (one or more values) handed by type to the page component that renders |
| **fragment** | a page with no `Page` whose `Props` returns only an error, rendering a named component with `RenderComponent`: a dialog, rows, a panel swapped into another page |
| **handler method** | `ServeHTTP(...)`: mutate, redirect, serve JSON, or (POST/PATCH/DELETE) render a partial via `RenderComponent`. A GET handler method only redirects or fails |
| **Middlewares method** | `Middlewares(...)`: middleware for the page and its descendants |

A layout is just a component that takes `children gsx.Node`; there is no layout route. `Content` is a
naming convention for a page's main region, not a framework concept.

## Request lifecycle

**The request says what it wants. `Props` is the normal page flow; returning an error breaks it.**

Route match → middleware → **TargetSelector** reads the request into a `RenderTarget` (what it wants) →
**Props** (the `RenderTarget` injectable) → if Props returns `(results…, nil)` or there is no Props, the
framework asks `target.Is(m)` for each of the page's components and renders the one it `Is`, else `Page`;
a target that `Is` several is an error. Props breaks the flow by returning an error:
`RenderComponent(c, more...)` renders those instead, `ErrSkipPageRender` means Props already responded,
anything else goes to the error handler. A page with `ServeHTTP` skips Props and component selection.

**There is no default selector.** Without `WithTargetSelector`, every request wants `Page`, so an htmx
partial request silently gets the full page. Full model: docs/rendering.md
(https://jackielii.github.io/structpages/rendering).

## 1. Routes

`route:"[METHOD] /path [Title]"`. No method means all methods.

```go
type pages struct {
    home   homePage   `route:"/{$} Home"`               // exact root
    about  aboutPage  `route:"/about About"`
    create createPage `route:"POST /items Create"`
    item   itemPage   `route:"/items/{itemId} Item"`
    files  filesPage  `route:"GET /files/{path...} Files"`
    admin  adminPages `route:"/admin Admin"`            // nested: children under /admin
}
type adminPages struct {
    dashboard dashboardPage `route:"/{$} Dashboard"` // /admin/
    users     usersPage     `route:"/users Users"`   // /admin/users
}
```

- **Never use a generic `{id}`; name every path param after its record** (`{jobID}`, `{itemID}`). A name
  may appear once along a composed path, so `{id}` blocks nesting one record group in another (`Mount`
  reports the repeat); `r.PathValue("id")` in middleware and a `URLFor` params map can't say which record
  they mean. `structpages-lint` reports `{id}` as `generic-param`; silence a deliberate one with
  `//structpages:lint:ignore generic-param`. In an existing app, rename when you touch the route.
- **Prefix subtrees use `{path...}`, not a trailing slash.** Routes are joined with `path.Join`, which
  drops the trailing slash, so `route:"/static/"` registers an exact match. See examples.md §12.
- Children register before parents; promoted (embedded) methods are ignored; only the `route:` tag is read.
- **The field name is optional.** An embedded page type takes its type name, which ids and `Ref` paths use.
- **Bare path or slash form.** A struct with `Page`, `Props` or `ServeHTTP` is served at its bare path
  (`/jobs/42`; `/jobs/42/` is 404). A group without a handler but with a `/{$}` child answers at the slash
  form; ServeMux redirects its bare path there (307), and `URLFor` gives the slash form. A group with
  neither a handler nor a `/{$}` child is 404 at both.
- **Turning a page with children into a handler-less group moves its URL**: `/dataset` becomes
  `/dataset/`, reached from the bare path only by a 307. Links from `URLFor` follow, but hard-coded paths,
  `HX-Location`/redirect targets and tests that request `/dataset` change. For an existing page, keep
  `Page`/`Props` on the struct to keep the bare path.

### Organising routes (suggestions)

The struct tree is the URL tree; use it to keep a feature's routes beside its handlers. These are for new
code: in an existing app, follow its layout and don't regroup routes unasked.

- **The root lists features**, each a group mounted at one segment: `Jobs jobs.Routes route:"/jobs Jobs"`.
  A group struct can live in the feature's own package.
- **One literal segment per tag, plus params.** When sibling tags share a leading segment, make it a group.
  A lone leaf needn't be wrapped.
- **Records are groups**: `Job` at `/{jobID}` with its page at `/{$}` and actions and sub-pages as siblings
  (`POST /cancel`, `/log`). Keep the group free of handlers; put what applies to the whole record in its
  `Middlewares`, which covers the index and every sibling.
- **Name params after their record** (`{jobID}`, never `{id}`): a name may appear only once along a path,
  and `Mount` reports a repeat as an error.
- Ids name the page by its field name and a hash of its path (`detail-6de969-summary`), so nesting doesn't
  lengthen them; `WithIDFunc` can join the path instead (`jobs-job-detail-summary`).
- Type lookups in `URLFor` ignore depth; a `Ref` may start at any uniquely named level (`Job.Cancel`).

See docs/routing.md "Organising routes".

## 2. Page shapes

**Props decides what to show; ServeHTTP decides what to do.** The methods say what kind of route it is:

| Route struct | Kind |
|---|---|
| Has `Page`, plus any region components (`Content`, `Orders`, `Invoices`, …); `Props` returns data and an error | page: a document. Navigation gets `Page`; an htmx request for a region gets that component (a partial) from the page's own URL, Props loading only its data |
| No `Page`; `Props(...) error` returning `RenderComponent(p.Dialog(...))` | fragment: its own route, swapped into a page, never a document |
| `ServeHTTP(w, r, ...) error` | action: POST/PATCH/DELETE may render a region; a GET only redirects or fails |
| `ServeHTTP(w, r, ...)`, no error | protocol: downloads, JSON, SSE, callbacks |

One route type per HTTP method: a GET fragment and its POST action are separate types sharing plain
functions, never one handler switching on `r.Method`. Full write-up: docs/route-conventions.md
(https://jackielii.github.io/structpages/route-conventions). A middleware that lands a browser opening a
fragment URL on the page above it (default ancestor, a `Landing` override, or a `SelfLanding` fragment
that redirects itself), and keeps fragment URLs out of history and caches: docs/fragment-guard.md
(https://jackielii.github.io/structpages/fragment-guard).

### Props + Page (rendering page)

```gsx
type itemPage struct{}

type itemProps struct {
    Item store.Item
}

func (p itemPage) Props(r *http.Request, s *store.Store) (itemProps, error) {
    it, err := s.Item(r.Context(), r.PathValue("itemId"))
    if err != nil {
        return itemProps{}, err
    }
    return itemProps{Item: it}, nil
}

component (p itemPage) Page(props itemProps) {
    <Layout title={props.Item.Name}>
        <p.Content props={props}/>
    </Layout>
}

component (p itemPage) Content(props itemProps) {
    <h1>{ props.Item.Name }</h1>
}
```

`Props` parameters are matched by type (`*http.Request`, `http.ResponseWriter`, `RenderTarget`,
`*PageNode`, request args, anything registered with `WithArgs`; §7). Its non-error results fill the
rendered component's parameters by type, each result used at most once, so one `Props` returning several
values serves several components, each declaring only what it needs. Components can also take the
per-request values, request args and `WithArgs` values.
Only the method named exactly `Props` is invoked; `UserListProps`-style helpers are ordinary methods you
call yourself. A page can also omit `Props` when `Page` needs no data.

### Props only (fragment)

```gsx
type editDialog struct{}

func (p editDialog) Props(r *http.Request, s *store.Store) error {
    it, err := s.Item(r.Context(), r.PathValue("itemId"))
    if err != nil {
        return err
    }
    return structpages.RenderComponent(p.Dialog(it))
}

component (p editDialog) Dialog(it store.Item) {
    <dialog open>{ it.Name }</dialog>
}
```

No `Page`, and `Props` returns only `error`. Use a fragment for what is fetched on demand or needs its own
params (a dialog, a click-opened panel); a region that loads with the page and refreshes in place is a
partial of that page instead. With several components, choose with `target.Is` inside
`Props` and still return `RenderComponent`. Never name a fragment's component `Page` (a browser opening the
URL gets bare markup) and never return data for the fallback to render (with no `Page`, a request that
wants none of its components is an error).

### Handler methods (`ServeHTTP`)

| Signature | Writer | Use for |
|---|---|---|
| `ServeHTTP(w, r)` | direct | plain `http.Handler` |
| `ServeHTTP(w, r) error` | buffered | HTML actions: return a partial (non-GET), an error or a redirect signal |
| `ServeHTTP(w, r, deps...)` | direct | JSON/API endpoints that own their status codes |
| `ServeHTTP(w, r, deps...) error` | buffered | HTML actions that need DI (`RenderTarget` is injectable too) |

The canonical HTMX form action mutates, then returns the refreshed partial:

```gsx
type addTodo struct{}

func (addTodo) ServeHTTP(w http.ResponseWriter, r *http.Request, s *store.Store) error {
    if err := s.Add(r.Context(), r.FormValue("text")); err != nil {
        return err
    }
    todos, err := s.List(r.Context())
    if err != nil {
        return err
    }
    return structpages.RenderComponent(<TodoList todos={todos}/>)
}
```

In a `.gsx` file an element literal is a Go expression; in a `.go` file call the generated function
(`TodoList(todos)`, or `Index{}.TodoList(todos)` for a page component; page structs are stateless, so a
zero-value receiver works across pages).

### Errors, redirects and the writer

- **Buffered `ServeHTTP` forms:** never write `w` and then return an error; the buffer is discarded before
  `WithErrorHandler` runs. Return the error. For a status code, return a typed error
  (`ErrorWithStatus{...}`) that the error handler unwraps with `errors.As`.
- **`Props` gets the unbuffered writer.** Setting headers or cookies is fine. Anything written to the body
  is sent as is and the error handler appends to it, so return errors instead of writing. If `Props`
  writes a complete response itself, return `structpages.ErrSkipPageRender`; that sentinel is honoured
  only from `Props`.
- **Redirects:** in an HTMX app return a control-flow error such as `Redirect{To: url}` and let the error
  handler send `HX-Location` for HTMX requests and `303` otherwise; `http.Redirect` inside an HTMX request
  makes the XHR follow the 3xx and swap the wrong page into the target. Build the URL with
  `structpages.URLFor(r.Context(), Page{}, params)`, never a string literal.
- **JSON endpoints** use the no-error DI form and write JSON error bodies themselves (no `http.Error`).
- **Streaming (SSE):** flush with `http.NewResponseController(w)`; it works through the buffered writer.

Worked versions of all of these, including the `WithErrorHandler` body: examples.md §13.

## 3. URLs

The recommended shape is `page |> url(params)` in markup and `structpages.URLFor(ctx, page, params)` in
Go, with `params` a `map[string]any` that fills both path and query placeholders.

| Page form | gsx | Use when |
|---|---|---|
| typed page | `{Detail{} \|> url(map[string]any{"itemId": id})}` | the type is mounted once |
| typed chain | `{[]any{components{}, entry{}} \|> url(params)}` | the same type is mounted under several parents |
| chain + fragment | `{[]any{list{}, "?page={page}&q={q}"} \|> url(params)}` | appending a query template |
| `Ref` / string | `{structpages.Ref("Admin.Settings") \|> url}` | the type cannot be imported (package cycle) |

- **Strict lookup:** a bare type mounted more than once is an error listing the matches; disambiguate with
  the chain. Leading typed values in `[]any` are chain steps; once a string appears, everything after it is
  a literal URL fragment.
- **Page groups resolve to their index:** `Section{} |> url` gives `/section/` (the `/{$}` child), which
  serves 200 directly. Don't hand-append slashes.
- **Auto-fill:** unfilled placeholders that are path params of the *current request's* route are filled
  from the request.
- A domain helper that chooses between pages may return `(string, error)` and sit in the hole directly:
  `action={postFormAction(ctx, post)}`.
- In Go code (Props, handlers, middleware) call `structpages.URLFor(r.Context(), ...)` and handle the
  error. Outside a request use `sp.URLFor(...)` on the `*StructPages` returned by `Mount`/`Parse`; it
  cannot auto-fill request params.

Never write an in-app URL as a literal; `structpages-lint` (§9) checks `URLFor`/`Ref`
calls and route literals in CI, and examples.md §14 adds a boot-time check for URLs it cannot see.

## 4. HTMX partials: one reference, three sites

One method or function reference drives three sites that must agree:

1. **Composition** — wrap the region: `<div id={Index.UserList |> id}>…</div>`.
2. **Trigger** — `hx-get={Index{} |> url}` (the page's own route) with `hx-target={Index.UserList |> target}`.
3. **Server** — the htmx target selector matches `HX-Target` back to the component; `Props` asks
   `t.Is(p.UserList)`, loads only that data, and the framework renders `UserList` with it.

Opt in at `Mount`, picking the selector for the htmx version:

```go
structpages.WithTargetSelector(structpages.HTMXRenderTarget)   // htmx 1.x/2.x: HX-Target is a bare id
structpages.WithTargetSelector(structpages.HTMXv4RenderTarget) // htmx 4: HX-Target is tag#id; HX-Request-Type: full wants Page
```

Both match `HX-Target` against the served page's components by generated id, by name with or without the
page prefix, or by suffix (`load-more` → `EventListLoadMore`).

```gsx
component (p Index) Content(props indexProps) {
    <input
        name="q"
        hx-get={Index{} |> url}
        hx-target={Index.UserList |> target}
        hx-trigger="input changed delay:300ms"
    />
    <div id={Index.UserList |> id}>
        <p.UserList pane={props.UserPane}/>
    </div>
}

component (p Index) UserList(pane userPaneProps) { … }

func (p Index) Props(r *http.Request, s *store.Store, t structpages.RenderTarget) (indexProps, userPaneProps, error) {
    if t.Is(p.UserList) {
        pane, err := p.userPane(r, s)
        return indexProps{}, pane, err // renders UserList(pane)
    }
    props, err := p.fullProps(r, s)
    return props, userPaneProps{}, err // renders Page, or Content when HX-Target names it
}
```

Renaming the method or moving the mount cannot desynchronise the sites because none holds a string id.
Never hand-write the id at one site and generate it at another. That includes tests, CSS and e2e
selectors (Playwright and the like): default ids carry a hash, so resolve them with `Parse` and `ID`
(`sp.ID(...)`) or, when selectors must be written by hand, use the full-path `WithIDFunc` recipe below.

**Id format.** A page component's id is the page's field name, a hash of its field-name path from the root,
and the method, kebab cased: `index-1bc04b-user-list`, or `users-6abed2-user-list` for a page
nested under `admin`. `WithIDFunc` takes any function from that path and method to the id: `strings.Join(path, "-")` gives
`admin-users-user-list`; a bare hash must start with a letter.
A standalone component is prefixed by its Go package (`dashboard-stats-widget`), so same-named components
in different packages never collide; `WithIDFunc` doesn't change these. `target` prepends `#`. Plain strings pass through both unchanged:
`"body" |> target` is `body`.

**Mounts.** Inside a page's own render, `p.X |> id` uses the current mount, so one struct mounted twice
yields different ids per mount. From outside, a type mounted twice under different paths is ambiguous
and errors; disambiguate
with a chain (`[]any{adminRoot{}, dashboard.Header}`), `structpages.Ref("AdminDash.Header")`, or make the
slot a standalone component.

**Regions shared across pages.** `ID(ctx, X)` and `Is(X)` are symmetric: a request targeting an element
with id `ID(ctx, X)` has a target that `Is(X)`, for the served page's components, standalone components,
and **other pages' components** (exact generated id only). A page whose markup reuses another page's region
recognises it with `t.Is(other.Content)` and renders with `RenderComponent`; if it doesn't, `Page` renders
— a whole document swapped into the region. Test partial responses for `<html`.

### JavaScript and interpolated attributes

Filters also work inside the `@{}` holes of `js` and `f` literals on an attribute; the error still
propagates from `Render`:

```gsx
<button @click=js`openIn(@{Index.Canvas |> target})`>Open</button>
<button hx-vals=js`{"pane": @{p.Detail |> id}}`>Load</button>
<tr hx-target=f`closest @{Index.Row |> target}`>…</tr>
```

Keep the literal on the native element that consumes it. A wrapper component takes the plain value
(`slot={Index.Canvas |> target}`) and builds the literal on its own element. A literal assigned inside a
`{{ }}` block has no error channel, so gsx rejects error-returning filters there. Never splice a generated
value in with `gsx.RawJS`.

## 5. RenderTarget and RenderComponent

`Props` returns `(results…, nil)` for the normal flow: the component the target `Is` renders (else
`Page`), its parameters filled by type from the results. `Is` has no side effects; asking it and then
returning no error still renders what the request wants. For pages with several independently updated
regions:

- **Partials get partial data**, not the page props struct. Return one value per region (distinct types)
  and zero values for what the request doesn't want; each component declares only its share.
- **The default branch loads full props**, never empty props: browser navigation, boosted swaps and
  unrecognised targets all need the whole page.
- **Break the flow with `RenderComponent`** to render something other than what the request wants: an
  empty state, an inline failure notice (for a status, set `Content-Type` then call `w.WriteHeader(...)` first), a standalone
  component, another page's component, or several regions.

```go
func (p Index) Props(r *http.Request, s *store.Store, t structpages.RenderTarget) (usersPane, groupsPane, error) {
    switch {
    case t.Is(p.UserList):
        users, err := p.users(r, s)
        return users, groupsPane{}, err // renders UserList(users usersPane)
    case t.Is(StatsWidget): // standalone component: not one of the page's, so Props renders it
        stats, err := loadStats(r.Context(), s)
        if err != nil {
            return usersPane{}, groupsPane{}, err
        }
        return usersPane{}, groupsPane{}, structpages.RenderComponent(StatsWidget(stats))
    default:
        users, err := p.users(r, s)
        if err != nil {
            return usersPane{}, groupsPane{}, err
        }
        groups, err := p.groups(r, s)
        return users, groups, err // renders Page(users usersPane, groups groupsPane)
    }
}
```

`RenderComponent(c, more...)` takes constructed components — `RenderComponent(p.UserList(pane))`,
`RenderComponent(<StatsWidget stats={stats}/>)`, `RenderComponent(other{}.Row(row))` — so the compiler
checks their arguments, and renders them in order as one response. Pages are stateless, so a zero-value
receiver builds another page's component. Several regions in one response: htmx 4 wraps each extra one in
`<hx-partial hx-target={p.Count |> target}>` (element literals work in a `.gsx` Props; in `.go` put the
wrapper in a component); htmx 2 marks the extra component's root `hx-swap-oob="true"`.

A custom `TargetSelector` may return any `RenderTarget`; the framework only calls `Is`, so a custom target
selects components like the built-in ones. `Is` must have no side effects.

### Keyed components: one instance of many

A page component rendered once per item gets one id per instance with the `key` filter: the component's
id, `--`, and the escaped key. A request targeting one instance `Is` the component, and `KeyOf(t)` returns
the key, so Props loads only that item. The key is a string: format it yourself, parse it back in Props.

```gsx
<tr id={Index.Row |> key(row.ID.String())}>
    <td><button hx-get={Index{} |> url} hx-target={Index.Row |> keytarget(row.ID.String())}
                hx-swap="outerHTML">Reload</button></td>
</tr>
```

```go
case t.Is(p.Row):
    id, err := uuid.Parse(structpages.KeyOf(t))
    if err != nil {
        return nil, Row{}, err
    }
    row, err := s.Row(r.Context(), id) // the key is client input: check the caller may see it
    return nil, row, err               // renders Row(row Row)
```

Never hand-build an instance id (`` f`@{Index.Row |> id}-@{row.ID}` ``): the htmx selectors can't select it,
and Props can't read the key back. `KeyOf` is `""` for an unkeyed target. A keyed id matches only exactly,
and also works for another page's component or a standalone component (Props recognises it with `t.Is`).

### Nested swap levels

Give each independently swappable region its own page component, outer wrapping inner:

- `Page` — full document (layout around `Content`). Cold loads and body swaps.
- `Content` — the page's main region, with its chrome (heading, back link, toolbar).
- `Detail` (or another name) — an inner region that swaps on its own and has **no** chrome.

```gsx
component (p fooDetail) Page(props fooProps) {
    <Layout><p.Content props={props}/></Layout>
}

component (p fooDetail) Content(props fooProps) {
    <a href={fooList{} |> url}>&larr; Foos</a>
    <div id={fooDetail.Detail |> id}><p.Detail props={props}/></div>
}

component (p fooDetail) Detail(props fooProps) {
    <dl>…fields, actions…</dl>
}
```

A master-detail list renders a mount with `id={fooDetail.Detail |> id}`; rows `hx-get` the detail route
targeting `fooDetail.Detail |> target`, and actions on the detail re-render `Detail`, never `Content`.
Embed or target the innermost level that has no chrome above it.

## 6. Middleware

```go
type MiddlewareFunc func(http.Handler, *structpages.PageNode) http.Handler
```

Global: `structpages.WithMiddlewares(a, b)` (first is outermost). Per subtree: a `Middlewares` method,
which can take DI arguments and applies to the page and all descendants:

```go
func (adminPages) Middlewares(auth *Auth) []structpages.MiddlewareFunc {
    return []structpages.MiddlewareFunc{auth.Require}
}
```

Middleware runs outside the error-return path, so it handles HTMX itself (set `HX-Location` rather than
sending a 3xx). See examples.md §7.

## 7. Dependency injection

```go
sp, err := structpages.Mount(mux, pages{}, "/", "App",
    structpages.WithArgs(appStore, logger),
    structpages.WithErrorHandler(errorHandler),
)
```

Registered values are matched by type into `Props`, `ServeHTTP`, `Middlewares`, `Init` and components. Each type may be registered once (use named types to register two values of one type).
A registered pointer also fills a value parameter, but a registered value does not fill a pointer
parameter, so register services as pointers. An interface parameter takes the one registration that
implements it, so a `Props` can declare a narrow interface and a test can call it with a fake; two
implementations of a `Props`/`ServeHTTP`/component parameter fail `Mount` (`Parse` doesn't check; a
component's parameters count Props' results as provided). Register a pointer to an interface variable
(`var s Store = pg; WithArgs(&s)`) to pick one. A missing dependency fails the request, not `Mount`.
`*PageNode` is always injectable. Application services go here, not in globals.

**Request args** are per-request values (current user, tenant, session): providers
`func(*http.Request) (T, error)` or `func(*http.Request, *PageNode) (T, error)`, run lazily, at most once
per request, the first time a parameter of type `T` needs one. Register mount-wide with
`structpages.WithRequestArgs(currentUser)`, or for a subtree with a page method `RequestArgs() []any` (which
may take `WithArgs` parameters); the nearest page's provider shadows outer ones of the same type. A
provider's error stops the request like a `Props` error. Fill order for any parameter: Props' results
(components only) → `w`, `r`, `RenderTarget`, `*PageNode` → request args → `WithArgs`.

```go
func currentUser(r *http.Request) (*User, error) { … }

sp, err := structpages.Mount(mux, pages{}, "/", "App",
    structpages.WithArgs(appStore),
    structpages.WithRequestArgs(currentUser),
)

func (p accountPage) Props(u *User, s *store.Store) (accountProps, error) { … }
```

## 8. Testing renders with a bare context

`URLFor`, `ID`, `IDTarget` (and so the filters) need the page tree in the context. In unit tests build it
without a mux:

```go
sp, err := structpages.Parse(pages{}, "/", "App", structpages.WithArgs(fakeStore))
if err != nil {
    t.Fatal(err)
}
ctx := sp.PageContext(context.Background())

var buf bytes.Buffer
if err := (itemPage{}).Page(props).Render(ctx, &buf); err != nil {
    t.Fatal(err)
}
```

Parse the canonical root even when the test exercises one module, so URLs to sibling modules resolve.
`structpages.CurrentPage(ctx)` is nil under `PageContext`; it is set only while serving a `Props`/component
page (not a `ServeHTTP` page).

## 9. Lint: structpages-lint

`structpages-lint` rebuilds the page tree from the `route` tags and `Mount` calls and checks every
`URLFor`/`ID`/`IDTarget`/`Key`/`KeyTarget`/`Within`/`Ref` call against it. That covers every
`|> url`/`id`/`target`/`key`/`keytarget` in `.gsx` too,
since gsx lowers them to those calls. It also flags hard-coded internal URLs in `href`/`hx-*`/`action`
attributes and route-shaped string literals in Go, `RenderTarget.Is` arguments that aren't a mounted
method or a function (`t.Is(p.Content())` calls instead of naming), and a `Mount` with no
`WithTargetSelector` whose pages' templates use htmx (`selector`). The compiler can't see any of this, because routes,
`Ref`s and param keys are strings to it. In a large app, where a route rename touches templates across many
packages, the linter is what turns a wave of 404s into a CI failure.

```shell
go get -tool github.com/jackielii/structpages/tools/lint/cmd/structpages-lint@latest
go tool structpages-lint ./...
```

- Run it in CI next to `go test`, from the module root so it finds the `Mount` calls. Pass `-tags` when
  pages are mounted behind build tags.
- Run it after renaming or moving a page, route, partial method or path param. Then fix what it reports;
  don't hunt for call sites by grep.
- Regenerate gsx (`go tool gsx generate .`) before linting: the analyzer reads the generated `.x.go`.
- Treat findings as bugs. Suppress (`//structpages:lint:ignore <category>`) only for a URL that is
  genuinely not a structpages route, e.g. a path served by another handler.

reference.md §Lint lists the categories, the gsx specifics and the suppression rules.

## Key rules

1. Read path params with `r.PathValue("itemId")`.
2. Never hand-build an in-app URL or a partial's id: use `url`, `id`, `target` (or `URLFor`/`ID`/`IDTarget`
   in Go) from page types and method references, and `key`/`keytarget` (`Key`/`KeyTarget`) for one
   instance of a component rendered per item.
3. No `must()`, no `urlFor`/`idFor` wrappers, no `gsx.RawJS` around generated values: holes and filters
   take `(T, error)` directly.
4. Partials take only their region's data (one `Props` result per region, filled by type); the default
   `Props` branch returns full props.
5. Return `(results…, nil)` to render what the request wants; return `RenderComponent(c, more...)` with
   constructed components to render anything else. Its other return values are then ignored.
6. `Is` has no side effects; recognising a target and returning no error still renders the component the
   target `Is`, or `Page`.
7. Don't write the body in `Props` or a buffered `ServeHTTP`; return errors. `ErrSkipPageRender` only from
   `Props`.
8. Strict lookups: disambiguate repeated mounts with a `[]any` chain; `Ref` only across import cycles.
9. Plain strings pass through `id`/`target` unchanged (`"body" |> target` is `body`).
10. htmx apps must opt in: `WithTargetSelector(HTMXRenderTarget)` (htmx 1/2) or
    `WithTargetSelector(HTMXv4RenderTarget)` (htmx 4). Without it every request renders `Page`.
11. A GET that shows something is a page (`Page`) or a fragment (no `Page`, `Props(...) error` returning
    `RenderComponent`); a GET `ServeHTTP` only redirects or fails. Push only page URLs to history.
12. Run `structpages-lint ./...` in CI and after every route or page rename; fix findings, don't suppress
    them.
