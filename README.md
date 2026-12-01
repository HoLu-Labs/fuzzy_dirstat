# dirstat

A fast, zero-config CLI for sizing document collections. Point it at a folder
and it reports how many documents, folders, and - most importantly - **pages**
are in there, with a breakdown by document type.

Typical use case: you have a directory (or a whole drive share) full of PDFs,
Office documents, and scans, and you need to know how big the corpus really is
before processing, migrating, or quoting work on it. File counts and bytes
don't answer that - page counts do.

```
$ dirstat --by-dir ~/data/sample_docs
Directory: /Users/you/data/sample_docs

  Documents: 10
  Folders:   3
  Pages:     34
  Sheets:    3 (Excel worksheets)
  Size:      12.4 KiB
  Pages unknown for 1 file(s) (not included in the pages total)

  TYPE           FILES  %      PAGES  SHEETS  SIZE
  PDF            3      30.0%  17             2.1 KiB
  Excel          1      10.0%  6      3       251 B
  Image          1      10.0%  1              4.9 KiB
  Other (.zip)   1      10.0%  0              2.0 KiB
  TIFF           1      10.0%  5              38 B
  Text           1      10.0%  1              11 B
  Word           1      10.0%  4              202 B
  Word (legacy)  1      10.0%  ?              2.9 KiB

Per subdirectory:
  DIRECTORY  FILES  PAGES  SIZE
  (root)     3      0+?    4.9 KiB
  contracts  3      22     1.9 KiB
  invoices   2      5      643 B
  scans      2      7      4.9 KiB
```

During interactive scans, dirstat first counts files without opening them. It then
shows the percentage of files processed and an approximate time remaining.
Progress goes to stderr when it is a terminal, so
you can still redirect the report or pipe JSON to another command.

Everything runs locally. No files are uploaded anywhere, no network access, no
telemetry.

## Installation

Prebuilt binaries are published for macOS, Linux, and Windows (amd64 and
arm64). No Go toolchain needed.

### macOS / Linux

```sh
curl -fsSL https://raw.githubusercontent.com/HoLu-Labs/fuzzy_dirstat/main/install.sh | sh
```

This downloads the latest release for your platform and installs it to
`/usr/local/bin/dirstat` (it uses `sudo` only if that directory isn't
writable). To install somewhere else:

```sh
curl -fsSL https://raw.githubusercontent.com/HoLu-Labs/fuzzy_dirstat/main/install.sh | DIRSTAT_INSTALL_DIR=~/bin sh
```

### Windows

Download `dirstat_windows_amd64.zip` (or `arm64`) from the
[latest release](https://github.com/HoLu-Labs/fuzzy_dirstat/releases/latest),
unzip it, and place `dirstat.exe` anywhere on your `PATH`. Then run it from
PowerShell or cmd:

```powershell
dirstat C:\path\to\documents
```

### With Go (any platform)

If you have [Go](https://go.dev/dl/) 1.25+ installed:

```sh
go install github.com/HoLu-Labs/fuzzy_dirstat/cmd/dirstat@latest
```

The binary lands in `$(go env GOPATH)/bin` (usually `~/go/bin`; on Windows
`%USERPROFILE%\go\bin`) - make sure that directory is on your `PATH`.

### Verify

```
$ dirstat --version
dirstat <version> (FDS <reference version>)
```

## Usage

```
dirstat [flags] <path>

Flags:
  --html     emit a self-contained HTML report
  --json     emit JSON instead of a table (for scripting)
  --by-dir   include folder totals (expandable subfolders in HTML)
  --hidden   include dotfiles and dot-directories (skipped by default)
  --fds-settings <file>  read a local FDS settings JSON export
  --version  print dirstat and reference FDS versions
  --num-workers <n>  process up to n files in parallel (default 2)
  -v         list files that failed page counting
```

`dirstat` always scans recursively: the numbers cover `<path>` and every
subdirectory below it.

For example, `dirstat --num-workers 4 ~/Documents` counts up to four files at once.
Each file uses one worker. Additional workers can help when several documents
need layout at the same time. They also increase peak memory and disk activity.
The maximum is the number of logical CPUs visible to dirstat, with at least
two workers available on every machine.

### HTML report

Save the report outside the folder being scanned so the shell does not add the
output file to the inventory. On macOS, for example:

```sh
dirstat --html --by-dir ~/Documents > /tmp/dirstat-report.html
open /tmp/dirstat-report.html
```

The report opens offline. It includes counted pages, unknown counts, file
types, the scan date, tool versions and effective page-count settings. Use
`--by-dir` to explore expandable subfolders at every depth. Each folder total
includes its descendants. The `(root)` row counts only files directly in the
scanned folder. Use `-v` to include error paths and messages.

### JSON output

`--json` mirrors the table data in a stable machine-readable shape:

```json
{
  "root": "/Users/you/data/sample_docs",
  "documents": 10,
  "folders": 3,
  "pages": 34,
  "sheets": 3,
  "bytes": 12682,
  "filesWithUnknownPages": 1,
  "types": [
    { "type": "PDF", "files": 3, "pages": 17, "bytes": 2168 },
    { "type": "Excel", "files": 1, "pages": 6, "sheets": 3, "bytes": 251 }
  ],
  "dirs": [
    { "dir": "contracts", "files": 3, "pages": 22, "bytes": 1968 }
  ],
  "errors": []
}
```

`dirs` is present with `--by-dir`; `errors` lists files that could not be
parsed. Example: total pages across a corpus, straight from the shell:

```sh
dirstat --json ~/data/sample_docs | jq .pages
```

## How pages are counted

Dirstat measures the logical pages produced by one FDS document ingest per
file. Run `dirstat --version` to see the corresponding FDS release. The
default scan uses that release's default settings.

| Files | Counting rule |
| --- | --- |
| PDF, PNG, JPEG, TIFF | Count pages or frames after applying FDS's physical-length and strip-splitting rules. |
| Excel (including legacy XLS), CSV, TSV | Count the pages of the worksheet layout. Wide sheets span column groups. Large workbooks can use text pages of 200 populated rows per sheet, and long sheets can be summarized. The sheets column counts Excel worksheets independently. |
| Word, PowerPoint, Outlook MSG, plain text, Markdown, HTML | Lay out the document with the FDS renderer and count its pages, including slide overflow. |
| Unsupported content | Include the file and its bytes in inventory with zero pages. |

Detection uses the file contents and FDS's filename rules. Unreadable files
and files exceeding layout limits are reported as unknown and excluded from
the page total. Use `-v` for paths and errors.

To match a deployment, save its `GET /v1/settings` response as a local JSON
file, then run `dirstat --fds-settings settings.json <folder>`. The export
includes the extraction and graph settings that affect spreadsheet layout.
Set `FUZZYDS_PDF_MAX_PAGES` separately if the deployment overrides it.
The scan runs locally and reads no deployment usage or remaining quota.
It measures layout before OCR, embedding, and storage. Those later steps can
still fail when the file is ingested.

## Behavior details

- Hidden files and directories (names starting with `.`, e.g. `.DS_Store`,
  `.git`) are skipped unless `--hidden` is passed.
- Symlinks are not followed; only regular files are counted.
- Isolated workers count pages. Large CSV and TSV files, including delimited
  text files, are read a record at a time. Other supported formats use an input
  buffer limited to 512 MiB per file. Each worker targets 768 MiB of Go memory
  and exits if its sampled usage exceeds 1.5 GiB. If a worker exits during
  layout, the file stays in the inventory with unknown pages and the scan
  continues. Use `-v` or `--json` to see the affected paths.
- Exit codes: `0` success, `1` the path doesn't exist or isn't a directory,
  `2` bad usage.

## Development

```sh
go test ./...    # unit tests (fixtures are generated in-test, no binaries in the repo)
go vet ./...
go build -o dirstat ./cmd/dirstat
```

Layout: `cmd/dirstat` is the CLI (flags and rendering), `internal/scan` walks
the tree and aggregates, and the versioned `pagination` module supplies the FDS layout routines.

Releases are cut by pushing a version tag (`git tag v0.2.0 && git push origin
v0.2.0`); GitHub Actions builds the binaries for every platform with
GoReleaser and publishes them on the release.

## License

MIT - see [LICENSE](LICENSE).
