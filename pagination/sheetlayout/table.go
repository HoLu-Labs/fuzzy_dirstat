package sheetlayout

type Table struct {
	Layout Layout
	Rows   []Row
	Title  []Row
	// Blocks are the label rows of a block layout (Layout.Blocks), one per
	// block; a row's Block names its block, from 1.
	Blocks []Row
	// File is what the file carries outside its cells.
	File FileValues
}

// FileValues is what a file carries outside its cells: its name without
// its extension, and the folder path it was uploaded under, root first
// ("/sales/North Region").
// They follow each file, so a rule on them holds for every file of the
// layout, which is what a value no cell of the sheet states needs.
type FileValues struct {
	Name string
	Path string
}
