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

FDS and dirstat share the versioned `pagination` module. Make changes to
detection or layout there, exercise them against FDS ingest, and run the
module tests as well as the CLI tests. Use generated synthetic documents
for fixtures. Update the pinned package version in both consumers when
releasing changes to the rules.
