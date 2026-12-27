# v0.22.3 candidate

The reflection tests now check the December 21 google.api.http descriptor.
The examples select Flowy v0.16.1, Guardy v0.16.1, Prompty v0.18.3 and Routery
v0.8.1. Core APIs and the gRPC transport are unchanged. No application code
migration is required. Consumers copying the examples should update their
module requirements together and inspect `go list -m all` after tidy.

Run `make check-published` to compare both peer sets against v0.22.2, then
validate the candidate archives following the release runbook. To roll back,
restore the previous go.mod and go.sum for the whole application, including
all Toolsy modules at v0.22.2, and rerun its tests.
