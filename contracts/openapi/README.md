# OpenAPI adapter contract

HTTP redirects are allowed only for requests that started as GET/HEAD and stay within the original scheme/hostname/effective-port origin. POST/PUT/PATCH/DELETE/OPTIONS never redirect, even when a redirect rewrites the method to GET. Hosts configure the final specification URL and execution endpoint (`Options.BaseURL` or contract servers) explicitly. A refused redirect exposes `*httptool.RedirectError` through the error chain without authorizing argument correction or retry; the original request may already have produced effects. URL and dial-time SSRF checks remain enforced.

Supported source is JSON OpenAPI 3.0.x. Discovery validates it with kin-openapi before publishing tools. OpenAPI 3.1, YAML, external references and recursive schemas are rejected with `UnsupportedError`; repeated acyclic local schema references are supported. Source nesting is limited to 128 containers / 100,000 JSON tokens, projection to 64 levels / 4,096 nodes per operation. Discovery never fetches references.

Tool arguments are `{ "path": {...}, "query": {...}, "body": <JSON value> }`. Parameter identity is `(in, name)` and operation parameters override path-item parameters with the same identity. Required locations and body presence are enforced; unknown argument keys are rejected. Body can be any JSON shape and is sent only when present. Only `application/json` bodies for POST/PUT/PATCH are supported; other methods with a requestBody declaration are rejected.

Path parameters support required scalar values with `simple` style. Query parameters support scalar values and homogeneous scalar arrays with `form` style; arrays use repeated keys when explode is true (default), comma-separated values otherwise. Empty arrays are RFC6570 undefined variables and omit the query key in both modes. Object parameters, header/cookie parameters, `allowReserved`, parameter content and other styles are rejected during discovery. Credentials remain host inputs; no parameter can replace host Authorization.

Schema projection preserves type, enum, numeric/string/array/object limits, pattern, uniqueness, required, additionalProperties, allOf/anyOf/oneOf/not, descriptions and defaults. Local schema references are expanded under the traversal budget. OpenAPI 3.0 exclusive bounds become JSON Schema numeric bounds; nullable extends the declared type while retaining other constraints (including enum). Unsupported schema keywords, directional readOnly/writeOnly, discriminator and XML shapes are rejected recursively. Formats are rejected rather than advertised without matching OpenAPI validation semantics. Defaults are annotations and are not inserted into requests.

GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS operations are supported. Selected TRACE operations and unsupported AllowedMethods entries are rejected. Server selection uses operation, path and document precedence; relative URLs resolve against the fetched specification URL, and host BaseURL overrides source servers. Naming follows stable sorted path/method traversal; collisions receive a bounded identity hash suffix. Only declared successful response statuses are accepted; content-free responses must have no body and produce an explicit empty result. JSON responses are emitted as JSON and pass the core wire validation. Declared successful JSON response schemas must share one contract and are published as the executable output schema; heterogeneous response contracts and non-JSON declared success content are rejected. Response reads have an exact byte limit: oversized JSON or text returns an error, never sliced JSON. Non-2xx HTTP statuses are errors. Links, callbacks and business authorization are outside this adapter's execution boundary.

`Options.HTTPSettings` accepts `httptool.ClientSettings` for explicit timeout/TLS
configuration. Custom HTTPClient/Do/transport/proxy ports are unsupported.
`ParseURLWithCleanup` returns generated tools and one owned idle-pool closer;
discovery and all operations share that pool. Stop new calls before disposal;
active calls remain unaffected. Ordinary `ParseURL` retains bounded 90-second
idle expiry. TLSConfig is cloned; referenced roots, certificates and callback
state must remain immutable.

The specification read limit is 8 MiB. The default result limit is 512 KiB.
The 3.0.x Reference Object has no sibling override semantics. This adapter
rejects siblings on component references before loading, including descriptions,
to prevent silently discarded or merged constraints. Use a separate schema
with explicit allOf for composition. Non-JSON documents (including YAML),
3.1 and 3.2.1 documents, external references and cyclic schema projections
fail with UnsupportedError and no catalog. Component cycles are rejected
even outside selected operations. Literal data in defaults, enum values and
examples is never followed as a reference. The same applies to Link
parameters and requestBody and to extension payloads in Paths and Responses.
Property and component names that start with x- still identify real entries. See [the dialect decision](dialect.md).

During validation a local JSON Pointer can reach a nested object, for example
a property referenced from a 400 response. The error response can be inline
or a reusable component. The executable projection still accepts references
only to whole components of the expected kind. Give a nested input or success
schema its own name under components.schemas before referencing it.
