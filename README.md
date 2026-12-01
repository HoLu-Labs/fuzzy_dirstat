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
  Pages:     30
  Sheets:    3 (Excel, counted as pages)
  Size:      12.4 KiB
  Pages unknown for 1 file(s) (not included in the pages total)

  TYPE           FILES  %      PAGES  SHEETS  SIZE
  PDF            3      30.0%  17             2.1 KiB
  Excel          1      10.0%  3      3       251 B
  Image          1      10.0%  1              4.9 KiB
  Other (.zip)   1      10.0%  0              2.0 KiB
  TIFF           1      10.0%  5              38 B
  Text           1      10.0%  0              11 B
  Word           1      10.0%  4              202 B
  Word (legacy)  1      10.0%  ?              2.9 KiB

Per subdirectory:
  DIRECTORY  FILES  PAGES  SIZE
  (root)     3      0+?    4.9 KiB
  contracts  3      19     1.9 KiB
  invoices   2      5      643 B
  scans      2      6      4.9 KiB
```

During interactive scans, dirstat shows how many files it has found and processed.
Once discovery finishes, it shows the percentage of files processed and an
approximate time remaining. Progress goes to stderr when it is a terminal, so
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
dirstat 0.1.0
```

## Usage

```
dirstat [flags] <path>

Flags:
  --json     emit JSON instead of a table (for scripting)
  --by-dir   also print a rollup per immediate subdirectory
  --hidden   include dotfiles and dot-directories (skipped by default)
  --version  print version and exit
  -v         list files that failed page counting
```

`dirstat` always scans recursively: the numbers cover `<path>` and every
subdirectory below it.

### JSON output

`--json` mirrors the table data in a stable machine-readable shape:

```json
{
  "root": "/Users/you/data/sample_docs",
  "documents": 10,
  "folders": 3,
  "pages": 30,
  "sheets": 3,
  "bytes": 12682,
  "filesWithUnknownPages": 1,
  "types": [
    { "type": "PDF", "files": 3, "pages": 17, "bytes": 2168 },
    { "type": "Excel", "files": 1, "pages": 3, "sheets": 3, "bytes": 251 }
  ],
  "dirs": [
    { "dir": "contracts", "files": 3, "pages": 19, "bytes": 1968 }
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

| Type | Extensions | Method |
| --- | --- | --- |
| PDF | `.pdf` | Exact count read from the PDF page tree (via [pdfcpu](https://github.com/pdfcpu/pdfcpu)). Full spec validation is deliberately skipped so imperfect-but-real PDFs still count. |
| Word | `.docx` `.docm` | `Pages` value from the document's embedded `docProps/app.xml` metadata, as last saved by Word. |
| PowerPoint | `.pptx` `.pptm` | `Slides` from `docProps/app.xml`; 1 slide = 1 page. |
| Excel | `.xlsx` `.xlsm` | Worksheets counted from `xl/workbook.xml`; 1 sheet = 1 page. Sheets are also shown in their own column. |
| TIFF | `.tif` `.tiff` | Frames counted by walking the IFD chain, so multi-page scans count correctly. |
| Image | `.jpg` `.jpeg` `.png` `.gif` `.bmp` `.heic` `.webp` | 1 page each. |
| Legacy Office | `.doc` `.xls` `.ppt` | Counted as documents; pages reported as **unknown** (these OLE2 formats carry no reliable page metadata). |
| Text | `.txt` `.md` `.csv` `.xml` `.json` `.html` `.eml` ... | Counted as documents; 0 pages. |
| Everything else | any other extension | Counted as documents, grouped as `Other (.ext)`; 0 pages. |

### Accuracy notes

- **The pages total is never inflated by guesses.** Files whose page count
  can't be determined (legacy Office, corrupt files) are excluded from the
  total and reported on the "Pages unknown for N file(s)" line. In tables they
  show as `?` (all files unknown) or `+?` (some files unknown).
- **Corrupt or unreadable files never abort a scan.** They are tallied under
  their type and listed with `-v`.
- Word page counts come from metadata written at save time; a `.docx` edited
  without being repaginated can be off by a page or two. PDF and TIFF counts
  are exact.
- Files are classified by extension, not content sniffing.

## Behavior details

- Hidden files and directories (names starting with `.`, e.g. `.DS_Store`,
  `.git`) are skipped unless `--hidden` is passed.
- Symlinks are not followed; only regular files are counted.
- Page counting runs on a worker pool sized to the CPU count, so large corpora
  scan quickly.
- Exit codes: `0` success, `1` the path doesn't exist or isn't a directory,
  `2` bad usage.

## Development

```sh
go test ./...    # unit tests (fixtures are generated in-test, no binaries in the repo)
go vet ./...
go build -o dirstat ./cmd/dirstat
```

Layout: `cmd/dirstat` is the CLI (flags and rendering), `internal/scan` walks
the tree and aggregates, `internal/pages` classifies files and counts pages
per format. The only external dependency is pdfcpu, used for PDF parsing.

Releases are cut by pushing a version tag (`git tag v0.2.0 && git push origin
v0.2.0`); GitHub Actions builds the binaries for every platform with
GoReleaser and publishes them on the release.

## License

MIT - see [LICENSE](LICENSE).
