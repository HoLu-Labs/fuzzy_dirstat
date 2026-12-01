# FDS page counting

This Go module supplies the layout routines used by FDS document ingest and
the offline dirstat CLI. Its reference service release is available as
`pagination.ReferenceVersion`.

Create a counter with `pagination.NewCounter(pagination.Defaults())`, call
`Count(ctx, filename, data)` for each file, and call `Close()` after the scan
workers finish. The filename participates in text-format detection. Inspect
the error and `Result.Supported` before adding pages to a total.

From this directory, run `go test ./...` and `go vet ./...`. Module release
tags use the prefix `pagination/v`. The CLI uses a separate root version tag.
