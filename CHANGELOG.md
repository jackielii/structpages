# Changelog

Notable changes to structpages, newest first. Breaking changes say how to migrate. The linter,
`tools/lint`, is a separate module with its own tags (`tools/lint/vX.Y.Z`); its changes are listed
under the library release they shipped with.

Releases before v0.11.1 are described in the [GitHub releases](https://github.com/jackielii/structpages/releases).

## Unreleased

### Changed

- **`Mount` and `Parse` report a path parameter name repeated along one route** as an error naming both
  routes, such as a group at `/jobs/{id}` holding a page at `/steps/{id}`. Before, ServeMux panicked
  registering the composed pattern.

### Docs

- Routing: **never use a generic `{id}`**; name each path parameter after its record (`{jobID}`), and why:
  it blocks nesting record groups, and `r.PathValue("id")` and `URLFor` params can't say which record they
  mean. The examples use record-named parameters.

### structpages-lint

- New `generic-param` category: a `route` tag with a `{id}` parameter, in any case. Silence a deliberate
  one with `//structpages:lint:ignore generic-param`.

## v0.13.0 (2026-12-02)

### Breaking

- **Generated element ids are `<page>-<hash>-<method>`.** `ID`, `IDTarget`, `Key` and `KeyTarget` now
  give the page's field name, a 6-hex hash of its field-name path and the method, kebab-cased:
  `users-6abed2-user-list` for a page mounted at `admin.users`. Ids stay short however deep the tree,
  and an id changes only when its own page is renamed or moved, never because of other pages.

  Before, an id was the full field-name path (`admin-users-user-list`) until it passed 40 characters.
  Past that it became `<page>-<method>`, with a hash only when another page shared the name. Adding or
  removing a page with the same name anywhere in the app changed those ids.
- **`WithMaxIDLength` is removed.** There is no length budget any more.

**Migration**

- Delete `WithMaxIDLength(n)` from `Mount` and `Parse` calls.
- Every generated id changes. Code that builds ids with `ID`/`IDTarget`/`Key`/`KeyTarget` (or the gsx
  `id`/`target`/`key`/`keytarget` filters) needs nothing. Anything that hard-codes an id (tests, CSS,
  JavaScript, e2e selectors, a literal `HX-Target`) must be updated: generate it instead, or get ids you
  can write by hand from the struct tree with the full-path recipe:
  `WithIDFunc(func(path []string) string { return strings.Join(path, "-") })`.

### Added

- `WithIDFunc(func(path []string) string)`: builds ids yourself. It gets the page's field-name path
  then the method, `["admin", "users", "user-list"]`, and returns the whole id, so a bare hash works.
  `Mount` rejects an id that doesn't start with a letter (`#`+id must be a CSS selector), isn't
  letters, digits, `-` and `_`, ends with `-` or holds `--` (the `Key` separator), and ids that
  collide. The docs give recipes for full-path ids (`admin-users-user-list`) and hash-only ids.

### Performance

- A standalone function component's id is cached after its first use, so `ID` and `IDTarget` on a
  function no longer allocate.

### Docs

- Routing: **Organising routes**. The root lists features; a feature is a group struct that can live
  beside its handlers; one literal segment per tag; records are groups with a `/{$}` index; parameters
  are named after their record.
- Routing: **Groups and trailing slashes** states when a struct is served at its bare path and when
  ServeMux redirects to the trailing-slash form.
- Routing: a route's field name is optional; an embedded page type takes its type name.
- Routing: turning a page that has children into a handler-less group moves its URL to the slash form.

## v0.12.0 (2026-11-09)

### Breaking

- **`PageNode.Props` is the `Props` method**, `*reflect.Method`, nil when the page has none (#53).
  It was a `map[string]reflect.Method` of every method ending in `Props`. Only `Props` itself was ever
  called, and a page whose only such method was a helper got a handler that failed at request time.

**Migration**

```go
// before
if m, ok := pn.Props["Props"]; ok { use(m) }
// after
if m := pn.Props; m != nil { use(*m) }
```

### Docs

- Route conventions: pages, partials, fragments and actions, and how to tell them apart (#52).

### structpages-lint v0.1.21

- Type-checks only packages that depend on structpages, checks packages in parallel, and reuses an
  earlier run's findings when its inputs are unchanged (`-cache=false` to disable) (#54).
- `-tags` can be repeated to lint several builds in one run: `-tags '' -tags devtools`.
- Findings are printed in file and position order.

## v0.11.1 (2026-11-08)

### Performance

- `URLFor` looks pages up in an index built at `Mount` instead of scanning the tree (#49).
- `ID`, `IDTarget`, `Key` and `KeyTarget` resolve from indexes and cached ids, without allocating
  (#51).
