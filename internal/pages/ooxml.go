package pages

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
)

// appProps mirrors the fields we need from docProps/app.xml.
type appProps struct {
	Pages  int64 `xml:"Pages"`
	Slides int64 `xml:"Slides"`
}

func readZipEntry(path, name string) ([]byte, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("%s: no %s entry", path, name)
}

func readAppProps(path string) (appProps, error) {
	data, err := readZipEntry(path, "docProps/app.xml")
	if err != nil {
		return appProps{}, err
	}
	var props appProps
	if err := xml.Unmarshal(data, &props); err != nil {
		return appProps{}, err
	}
	return props, nil
}

func docxPageCount(path string) (int64, error) {
	props, err := readAppProps(path)
	if err != nil {
		return 0, err
	}
	if props.Pages <= 0 {
		return 0, fmt.Errorf("%s: app.xml has no page count", path)
	}
	return props.Pages, nil
}

func pptxSlideCount(path string) (int64, error) {
	props, err := readAppProps(path)
	if err != nil {
		return 0, err
	}
	if props.Slides <= 0 {
		return 0, fmt.Errorf("%s: app.xml has no slide count", path)
	}
	return props.Slides, nil
}

// workbook mirrors the sheet list in xl/workbook.xml.
type workbook struct {
	Sheets []struct{} `xml:"sheets>sheet"`
}

func xlsxSheetCount(path string) (int64, error) {
	data, err := readZipEntry(path, "xl/workbook.xml")
	if err != nil {
		return 0, err
	}
	var wb workbook
	if err := xml.Unmarshal(data, &wb); err != nil {
		return 0, err
	}
	if len(wb.Sheets) == 0 {
		return 0, fmt.Errorf("%s: workbook.xml lists no sheets", path)
	}
	return int64(len(wb.Sheets)), nil
}
