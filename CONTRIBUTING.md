# Contributing

Thanks for your interest in improving dirstat.

## Bugs and ideas

Open a [GitHub issue](https://github.com/HoLu-Labs/fuzzy_dirstat/issues). For
bugs, include your OS, the command you ran, and the output (or the file type
that was miscounted - never attach confidential documents).

## Pull requests

1. Fork the repo and create a branch from `main`.
2. Make your change. Please keep PRs focused on one thing.
3. Make sure checks pass locally:

   ```sh
   gofmt -l .        # should print nothing
   go vet ./...
   go test ./...
   ```

4. Open a pull request against `main`. CI runs the same checks and must pass
   before the PR can be merged; a maintainer will review and merge.

Direct pushes to `main` are blocked - all changes go through pull requests.

## Adding support for a new file type

Most contributions land in `internal/pages`: add the extension to the table in
`pages.go`, implement a counter if the format carries page information, and
add a test with an in-test generated fixture (see `pages_test.go` - no binary
fixtures in the repo, please). If a format has no reliable page metadata,
report pages as unknown rather than guessing; the pages total must never be
inflated.
