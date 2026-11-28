package model

// Duration bands (section 5.2). A single definition for the API and the UI.
const (
	BandShort uint8 = 1 << iota // ≤ 30 min
	BandLong                    // ≥ 31 min
)

// BandLimitMin is the longest duration of the short band, in minutes.
const BandLimitMin = 30

var bandCodes = map[string]uint8{"short": BandShort, "long": BandLong}

// BandCodes are the band codes in order from the shortest.
var BandCodes = []string{"short", "long"}

// BandOf returns the band for a duration in minutes; nil (unknown duration) belongs to none.
func BandOf(min *int) uint8 {
	switch {
	case min == nil || *min <= 0:
		return 0
	case *min <= BandLimitMin:
		return BandShort
	}
	return BandLong
}

// ParseBand converts a band code to a bit mask.
func ParseBand(code string) (uint8, bool) {
	b, ok := bandCodes[code]
	return b, ok
}

// Bands returns the band mask of a title (for a series the union over its episodes).
func (t *Title) Bands() uint8 {
	if t.Type != TypeSeries {
		return BandOf(t.RuntimeMin)
	}
	var m uint8
	for _, s := range t.Seasons {
		for _, e := range s.Episodes {
			m |= BandOf(e.RuntimeMin)
		}
	}
	return m
}
