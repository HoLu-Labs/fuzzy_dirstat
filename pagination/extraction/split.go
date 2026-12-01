package extraction

import "math"

// Axis names the page axis a long page is cut along: its longer one.
type Axis int

const (
	// AxisVertical: slices stack top to bottom (a portrait strip).
	AxisVertical Axis = iota
	// AxisHorizontal: slices run left to right (a landscape strip).
	AxisHorizontal
)

// SliceOverlapInches is how far a slice's image reaches past its own band on
// each interior side, so a text line that sits on a cut is whole in at least
// one slice. Adjacent slices therefore share twice this much of the page;
// TrimToOwnedBand removes the words each slice does not own so no text is
// indexed twice.
const SliceOverlapInches = 0.5

// Slice is one cut of a long page along its longer axis. Every field is a
// fraction of that axis in 0..1, measured from the top (AxisVertical) or the
// left (AxisHorizontal).
type Slice struct {
	// Start and End bound what the slice shows: its own band plus the
	// overlap on each interior side, clamped to the page.
	Start, End float64
	// OwnStart and OwnEnd bound the band whose words this slice keeps. The
	// bands of one page's slices tile 0..1 exactly.
	OwnStart, OwnEnd float64
}

// PlanSlices cuts a page whose longer side is lengthInches and shorter side
// is breadthInches into equal slices so that no slice, overlap included, is
// longer than maxInches: a 121-inch page at the 20-inch default becomes 7
// slices whose own bands are 17.3 in, rather than six of 20 and a 1-inch
// remnant that would still cost a page. Because a slice never exceeds the
// maximum, reading the cut document back cuts nothing further.
//
// Only a strip is cut: a page whose shorter side also exceeds the maximum
// (a plat, a map, or a photo whose declared resolution is a placeholder like
// the 72 DPI cameras write) cannot be made to fit by cutting along one axis,
// so it stays one page. It returns nil when the page needs no cut, which
// includes maxInches <= 0 (cutting disabled) and lengthInches <= 0.
func PlanSlices(lengthInches, breadthInches, maxInches float64) []Slice {
	if maxInches <= 0 || lengthInches <= 0 || lengthInches <= maxInches || breadthInches > maxInches {
		return nil
	}
	// The band a slice owns plus the overlap on both sides must fit the
	// maximum; the overlap never takes more than half of it.
	band := maxInches - 2*SliceOverlapInches
	if band < maxInches/2 {
		band = maxInches / 2
	}
	n := int(math.Ceil(lengthInches / band))
	if n < 2 {
		n = 2
	}
	overlap := SliceOverlapInches / lengthInches
	slices := make([]Slice, n)
	for k := range slices {
		own0 := float64(k) / float64(n)
		own1 := float64(k+1) / float64(n)
		if k == n-1 {
			own1 = 1
		}
		slices[k] = Slice{
			Start:    math.Max(0, own0-overlap),
			End:      math.Min(1, own1+overlap),
			OwnStart: own0,
			OwnEnd:   own1,
		}
	}
	return slices
}

// TrimToOwnedBand returns p with only the words whose centre, along the cut
// axis, lies in the slice's own band. The page's text is rebuilt from the kept
// words with each one's original preceding separator, so line breaks survive
// and every word span still indexes the returned text. Word boxes are in the
// slice's own normalized coordinates, as extraction produced them. A page
// without geometry cannot be trimmed and is returned unchanged.
func TrimToOwnedBand(p Page, s Slice, axis Axis) Page {
	if len(p.Words) == 0 {
		return p
	}
	span := s.End - s.Start
	if span <= 0 {
		return p
	}
	text := make([]byte, 0, len(p.Text))
	words := make([]Word, 0, len(p.Words))
	prevEnd := -1 // CharEnd of the previous word in original order
	for _, w := range p.Words {
		var centre float64
		if axis == AxisVertical {
			centre = (w.Box.Y0 + w.Box.Y1) / 2
		} else {
			centre = (w.Box.X0 + w.Box.X1) / 2
		}
		pos := s.Start + centre*span
		owned := pos >= s.OwnStart && (pos < s.OwnEnd || (s.OwnEnd >= 1 && pos <= 1))
		if owned {
			if len(words) > 0 && prevEnd >= 0 && prevEnd <= w.CharStart {
				text = append(text, p.Text[prevEnd:w.CharStart]...)
			}
			start := len(text)
			text = append(text, w.Text...)
			words = append(words, Word{Text: w.Text, CharStart: start, CharEnd: len(text), Box: w.Box})
		}
		prevEnd = w.CharEnd
	}
	out := p
	out.Text = string(text)
	out.Words = words
	return out
}
