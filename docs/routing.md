---
title: Routing
slug: /routing
sidebar_position: 4
---

# Routing

Routes are struct fields with `route:` tags. Format: `route:"[METHOD] /path [Title]"`.

```go
type pages struct {
    home    `route:"/{$}   Home"`             // exact root match
    about   `route:"/about About"`            // all methods (default)
    create  `route:"POST /create Create"`     // POST only
    detail  `route:"/item/{itemId} Item"`     // path parameter
    files   `route:"/files/{path...} Files"`  // wildcard
}
```

## Route tag format

1. **Path only**: `route:"/path"` — all HTTP methods, no page title.
2. **Path with title**: `route:"/path Page Title"` — all methods, title "Page Title".
3. **Method and path**: `route:"POST /path"` — POST only, no title.
4. **Full format**: `route:"PUT /path Update Page"` — PUT only, title "Update Page".

Supported HTTP methods: `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `CONNECT`, `OPTIONS`, `TRACE`. If no method is given, the route accepts all methods (internally stored as `ALL`).

Only the `route:` tag is read by the framework — any other tag on a route field is ignored.

The field name is optional. An embedded page type, as in the example above, takes its type name, and that name is what element ids and `Ref` paths use: `home`'s components get ids starting `home-`, and `Ref("home")` names it. Name the field when you want a different name, or when one type is mounted twice.

## `/{$}` — exact match

Go's ServeMux treats a trailing `/` as a prefix match: `route:"/"` would swallow every unmatched path under the mount point. Use `/{$}` for "exactly this path" — most commonly the index page of a [page group](./concepts.md):

```go
type adminPages struct {
    dashboard `route:"/{$} Dashboard"`    // matches /admin/ exactly
    users     `route:"/users Users"`      // matches /admin/users
}
```

## Path parameters

Path parameters use Go 1.22+ `http.ServeMux` syntax. Extract them in the Props method via `r.PathValue` — they are not passed as function arguments:

```go
type pages struct {
    userProfile `route:"/users/{userId} User Profile"`
    blogPost    `route:"/blog/{year}/{month}/{slug}"`
}

func (p userProfile) Props(r *http.Request) (UserProfileProps, error) {
    userID := r.PathValue("userId") // "123" if URL is /users/123
    return UserProfileProps{UserID: userID}, nil
}
```

```gsx
component (p userProfile) Page(props UserProfileProps) {
	<Layout>
		<h1>User Profile for { props.UserID }</h1>
	</Layout>
}
```

**Never use a generic `{id}`: name each path parameter after its record**, `/order/{orderID}/item/{itemID}`. A generic name causes three problems:

- **It blocks nesting.** Nested routes compose into one pattern, and a name may appear only once along it. A record group at `/{id}` can't hold another record group at `/{id}`, so code falls back to flat multi-segment tags (`/{id}/items/{itemID}/download`) instead of nested groups. `Mount` and `Parse` report a repeated name as an error naming both routes.
- **Middleware and guards can't tell records apart.** `r.PathValue("id")` in a middleware or a page reused under several parents doesn't say which record it got.
- **`URLFor` params don't say which record they mean.** A `{"id": …}` params map across a typed chain or a `Ref` names no record.

[`structpages-lint`](./lint.md) reports `{id}` (any case) as `generic-param`. If you really want one, silence that tag with `//structpages:lint:ignore generic-param` on the line above.

## Nested routes

Create hierarchical URL structures by nesting structs:

```go
type pages struct {
    admin adminPages `route:"/admin Admin Panel"`
}

type adminPages struct {
    dashboard `route:"/{$} Dashboard"`        // -> /admin/
    users     `route:"/users User List"`      // -> /admin/users
    settings  `route:"/settings Settings"`    // -> /admin/settings
}
```

A struct like `adminPages` that has no render of its own — no `Page` or `ServeHTTP`, only child pages — is a **page group**. It is never served at its bare path; `/admin` 307-redirects to `/admin/`, which its `/{$}` page serves. `URLFor` on a page group returns the index child's URL with the canonical trailing slash (see [URLFor](./urlfor.md)).

Children register before parents on the mux, so nested-route conflicts resolve correctly without you ordering anything by hand.

### Groups and trailing slashes

Whether a nested struct answers at its bare path depends on whether it has a handler of its own:

| The struct | `/jobs/42` | `/jobs/42/` | `URLFor` gives |
|---|---|---|---|
| has a `Page`, `Props` or `ServeHTTP` (it renders, and its children nest under it) | served | 404 | `/jobs/42` |
| has none, only children, one at `/{$}` (a page group) | 307 to `/jobs/42/` | the `/{$}` child | `/jobs/42/` |
| has none and no `/{$}` child | 404 | 404 | the group's own path |

The redirect is Go's ServeMux, not structpages: when `/jobs/{jobID}/{$}` is registered and `/jobs/{jobID}` isn't, ServeMux redirects the bare path to the one with the slash, keeping the method and body (307). Links from `URLFor` already point at the slash form, so the redirect only fires for typed or hand-built URLs.

**Turning a page into a group moves its URL.** If a page that has children loses its `Page`/`Props`/`ServeHTTP` and gains a `/{$}` child, `/jobs/42` becomes `/jobs/42/`, reached from the bare path only by the redirect. `URLFor` links follow; hard-coded paths, `HX-Location` and redirect targets, and tests that request the bare path change. For an existing page, keep its handler on the struct to keep the bare path.

## Organising routes

The struct tree is the URL tree, so it is also how routes are organised. These are suggestions, not rules; what they buy is locality: a feature's routes sit beside its handlers, and the root reads as a list of what the app does. They're for new code; an existing app keeps its layout until someone decides to regroup it, since regrouping can move URLs (above).

**The root lists features.** Each field is one feature, mounted at one segment:

```go
// app/routes.go
type routes struct {
    Home    homePage       `route:"/{$} Home"`
    Jobs    jobs.Routes    `route:"/jobs Jobs"`
    Dataset dataset.Routes `route:"/dataset Dataset"`
}
```

**A feature is a group struct.** Its index is `/{$}`, and its pages, sub-features and records are its fields. A struct type can live in any package, so a feature's routes can sit in the feature's package, beside its handlers; how you lay out the files is up to you.

```go
// jobs/routes.go
type Routes struct {
    Index  listPage  `route:"/{$} Jobs"`
    New    newPage   `route:"GET /new New job"`
    Create createJob `route:"POST /new Create"`
    Job    Job       `route:"/{jobID} Job"`
}
```

**One literal segment per tag, plus parameters.** When two or more sibling tags share a leading segment (`/survey/panel`, `/survey/export`), that segment is a group: give it a struct. A single leaf doesn't need wrapping: `route:"/crs/export"` with no siblings under `/crs` can stay as it is.

**Records are groups.** A record is a group at `/{jobID}`: its page is the `/{$}` index, and its actions and sub-pages are siblings of the index. Keep the group itself free of handlers. A group with a `Page` also works (see [the table above](#groups-and-trailing-slashes)), but a group that only groups gives the record one place for what applies to all of it, such as loading the job or checking access, in its `Middlewares`:

```go
type Job struct {
    Detail jobPage   `route:"/{$} Job"`
    Log    logPage   `route:"/log Log"`
    Cancel cancelJob `route:"POST /cancel Cancel"`
    Pause  pauseJob  `route:"POST /pause Pause"`
}

// Every page under the job, the index included.
func (Job) Middlewares() []structpages.MiddlewareFunc {
    return []structpages.MiddlewareFunc{loadJob}
}
```

**Name parameters after their record**: `{jobID}`, `{surveyID}`, never `{id}`. Nesting makes two levels with parameters common, and a name may appear only once along a path; see [path parameters](#path-parameters) for why, and the lint check that enforces it.

**What nesting changes:**

- Element ids name the page by its field name and a hash of its field-name path, so they stay short however deep the page sits: `detail-6de969-summary`. With the [full-path recipe](./api.md#withidfunc) for `WithIDFunc` the path itself names the page, `jobs-job-detail-summary`, and ids grow with depth.
- `URLFor` with a page type doesn't care how deep the page is. A `Ref` is a dotted path, `Ref("Jobs.Job.Cancel")`, which may start at any uniquely named level: `Ref("Job.Cancel")`.
- `URLFor` on a group gives its index's URL, with the trailing slash.

## Wildcard routes and static assets

Use the wildcard form for prefix subtrees. The framework joins nested paths with `path.Join`, which strips trailing slashes, so `route:"/static/"` would register as an exact match, not a prefix; `{path...}` is the right shape.

A module can serve its own assets as a field next to its pages, so `/admin` and `/admin/static/*` register together and follow the module's mount path:

```go
type adminPages struct {
    dashboard `route:"/{$} Dashboard"`
    users     `route:"/users Users"`
    Assets    staticFiles `route:"GET /static/{path...} Assets"`
}

//go:embed all:static
var staticFS embed.FS

var staticRoot = func() fs.FS {
    sub, err := fs.Sub(staticFS, "static")
    if err != nil {
        panic(err) // the directory is embedded above, so this can't fail at run time
    }
    return sub
}()

type staticFiles struct{}

func (staticFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    http.ServeFileFS(w, r, staticRoot, r.PathValue("path"))
}
```

- `r.PathValue("path")` is the file path, so no `StripPrefix` is needed.
- The module's `Middlewares` gate the assets too. For public assets, make `Assets` a sibling of the gated struct.
- Asset files are not pages: link them with a plain path or a build manifest (e.g. Vite), not `URLFor`.

## Serving under a path prefix

There are two ways to put an app under `/app`. If structpages owns the prefix, mount there: `Mount(mux, pages{}, "/app", "App")` registers `/app/...` routes and `URLFor` returns `/app/...` URLs.

If something upstream strips the prefix first — `http.StripPrefix("/app", mux)` or a reverse proxy that forwards `/app/x` as `/x` — mount at `/` and tell structpages the external prefix, so generated URLs still carry it:

```go
mux := http.NewServeMux()
if _, err := structpages.Mount(mux, pages{}, "/", "App", structpages.WithURLPrefix("/app")); err != nil {
    log.Fatal(err)
}
log.Fatal(http.ListenAndServe(":8080", http.StripPrefix("/app", mux)))
```

`WithURLPrefix` affects generated URLs only (`URLFor` and the `url` filter); routes register without it. A missing leading slash is added and a trailing one dropped, so `"app"`, `"/app"` and `"/app/"` are the same, and the root page's URL is `/app`.

## Never write an in-app URL as a string literal

Resolve URLs by page type — `structpages.URLFor(ctx, somePage{})` — so a moved route breaks the build (or the boot) instead of silently dangling. The [`structpages-lint`](./lint.md) `route-literal` check flags `.go` string literals that exactly equal a mounted route, and `url-attr` flags hard-coded paths in `.gsx` and `.templ` URL attributes.
