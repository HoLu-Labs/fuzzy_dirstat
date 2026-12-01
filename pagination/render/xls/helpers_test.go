package xls

// sheet is a worksheet collected densely for assertions: rows of cell
// text, each row as wide as its last cell record.
type sheet struct {
	Name string
	Rows [][]string
}

// collect is a Sink that keeps every cell record it is sent, the empty
// ones too, so tests see exactly what the reader emits.
type collect struct{ sheets []sheet }

func (c *collect) Sheet(name string) error {
	c.sheets = append(c.sheets, sheet{Name: name})
	return nil
}

func (c *collect) Cell(row, col int, text string) error {
	sh := &c.sheets[len(c.sheets)-1]
	for len(sh.Rows) <= row {
		sh.Rows = append(sh.Rows, nil)
	}
	for len(sh.Rows[row]) <= col {
		sh.Rows[row] = append(sh.Rows[row], "")
	}
	sh.Rows[row][col] = text
	return nil
}

func readSheets(data []byte) ([]sheet, error) {
	var c collect
	if err := Read(data, &c); err != nil {
		return nil, err
	}
	return c.sheets, nil
}
