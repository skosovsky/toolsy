# v0.22.4

The internal JSON parse error wrapper now returns a nil error interface when
given nil. Existing callers already check for a parse error. The public API
is unchanged and consumers need no code changes.

See the [historical designs and acceptance records](../../history/README.md)
for earlier releases. Run `go test -run '^TestWrapJSONParseErrorPreservesNil$' .`
at the module root to check both nil and non-nil inputs.

To roll back, restore the application's go.mod and go.sum with all Toolsy
modules at v0.22.3 and rerun its tests.
