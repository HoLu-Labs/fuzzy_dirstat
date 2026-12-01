package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"io"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/scan"
	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

//go:embed report.html
var reportSource string

//go:embed fonts/*.woff2
var reportFonts embed.FS

//go:embed fonts/LICENSE.txt
var fontLicenses string

// The template names bundled fonts, so reports can travel as a single offline file.
func reportFont(name string) (template.URL, error) {
	data, err := reportFonts.ReadFile("fonts/" + name + ".woff2")
	if err != nil {
		return "", err
	}
	return template.URL("data:font/woff2;base64," + base64.StdEncoding.EncodeToString(data)), nil
}

var reportTemplate = template.Must(template.New("report").Funcs(template.FuncMap{
	"group": group, "size": humanBytes, "font": reportFont, "fontLicenses": func() string { return fontLicenses },
}).Parse(reportSource))

func renderHTML(out io.Writer, sum *scan.Summary, settings pagination.Settings, verbose, hidden bool, completed time.Time) error {
	// Only the page-related settings projection is suitable for sharing.
	config, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	root, err := filepath.Abs(sum.Root)
	if err != nil {
		return err
	}
	build := version
	layoutVersion := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/HoLu-Labs/fuzzy_dirstat/pagination" {
				layoutVersion = dep.Version
				if dep.Replace != nil {
					layoutVersion = dep.Replace.Version
				}
				break
			}
		}
		if version == "dev" {
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" {
					build += " " + s.Value[:min(12, len(s.Value))]
				}
				if s.Key == "vcs.modified" && s.Value == "true" {
					build += " (modified)"
				}
			}
		}
	}
	return reportTemplate.Execute(out, struct {
		*scan.Summary
		Folder, Date, DisplayDate, Build, FDS, LayoutVersion, Settings string
		PDFLimit                                                       int
		WalkErrors                                                     int64
		Verbose, Hidden                                                bool
	}{
		Summary: sum, Folder: filepath.Base(root), Date: completed.Format(time.RFC3339), DisplayDate: completed.Format("Jan 2, 2006 at 3:04 PM MST"),
		Build: build, FDS: pagination.ReferenceVersion, LayoutVersion: layoutVersion, Settings: string(config), PDFLimit: settings.PDFMaxPages,
		WalkErrors: int64(len(sum.Errors)) - sum.UnknownPages, Verbose: verbose, Hidden: hidden,
	})
}
