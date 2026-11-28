package prehraj

import (
	"testing"
)

func TestReleaseKeyTellsTheReleasesApart(t *testing.T) {
	same := [][2]string{
		{"Bob a Bobek na cestách S01E16 Na mesici, CZ dabing (KATIKAA)", "Bob a Bobek na cestách S01E17 Na bobri rece, CZ dabing (KATIKAA)"},
		{"CZ_Pingu_S04E09_Chmeli.avi", "CZ_Pingu_S02E16_Chmeli.avi"},
		{"Bob a Bobek - 55 na Měsíci (by UgarE)", "Bob a Bobek - 61 Na Divokém Západě (by UgarE)"},
	}
	for _, p := range same {
		if a, b := releaseKey(p[0]), releaseKey(p[1]); a != b {
			t.Errorf("one release: %q (%s) and %q (%s)", p[0], a, p[1], b)
		}
	}
	other := [][2]string{
		{"Bob a Bobek na cestách S01E16 Na mesici, CZ dabing", "Bob a Bobek S01E16 Stehuji, CZ dabing"}, // another series of the name
		{"Bob a Bobek na cestách S01E16 Na mesici, CZ dabing (KATIKAA)", "Bob a Bobek na cestách S01E16 Na mesici, CZ dabing (TUTA)"},
		{"Bob a Bobek - 55 na Měsíci", "Bob a Bobek S01E16 Na mesici"}, // a bare number against S01E16
	}
	for _, p := range other {
		if a, b := releaseKey(p[0]), releaseKey(p[1]); a == b {
			t.Errorf("two releases: %q and %q are both %s", p[0], p[1], a)
		}
	}
}

func remapClient() *Client { return &Client{} }

func TestRemapByNamesMovesByTheNameAndLeavesAnotherSeriesOut(t *testing.T) {
	// "Bob a Bobek na cestách" (a database knows 2 seasons of 3 here): one release numbers it so, one through the seasons after the 3
	// episodes of the older series, and one release is the older series itself, with the same numbers
	cf := Want{Name: "Bob a Bobek", EpNames: map[Episode]string{
		{1, 1}: "Jak začali létat", {1, 2}: "V supermarketu", {1, 3}: "Hvězdy reklamy",
		{2, 1}: "Na Měsíci", {2, 2}: "Na Bobří řece", {2, 3}: "V aréně",
	}}
	r := func(title string) Result { return Result{URL: "https://prehraj.to/" + title, Title: title, Dur: 420} }
	groups := map[Episode][]Result{
		{1, 1}: {r("Bob a Bobek na cestách S01E01 Jak začali létat CZ"), r("Bob a Bobek S01E01 Králíci z klobouku CZ")},
		{1, 2}: {r("Bob a Bobek na cestách S01E02 V supermarketu CZ"), r("Bob a Bobek S01E02 Stěhují CZ")},
		{1, 3}: {r("Bob a Bobek S01E03 V restauraci CZ")},
		{1, 4}: {r("Bob a Bobek na cestách S01E04 Na Měsíci CZ"), r("Bob a Bobek S01E04 Hlídači v parku CZ")}, // the first season of 4: numbered through
		{1, 7}: {r("Bob a Bobek - 7 Na Měsíci (by UgarE)")},                                                   // after the 3 of the older series
		{1, 8}: {r("Bob a Bobek - 8 Na Bobří řece (by UgarE)")},
		{1, 9}: {r("Bob a Bobek - 9 (by UgarE)")}, // no name: its release is 3 off, it is moved too
	}
	notes := remapByNames(remapClient(), cf, []string{"Bob a Bobek"}, groups)

	titles := func(ep Episode) map[string]bool {
		out := map[string]bool{}
		for _, x := range groups[ep] {
			out[x.Title] = true
		}
		return out
	}
	if g := titles(Episode{1, 1}); len(g) != 1 || !g["Bob a Bobek na cestách S01E01 Jak začali létat CZ"] {
		t.Errorf("1x01 keeps only its own recording: %v", g)
	}
	if g := titles(Episode{1, 4}); len(g) != 1 || !g["Bob a Bobek na cestách S01E04 Na Měsíci CZ"] {
		t.Errorf("numbered through the seasons, the recording stays where it is: %v", g)
	}
	if g := titles(Episode{2, 1}); !g["Bob a Bobek - 7 Na Měsíci (by UgarE)"] {
		t.Errorf("the name of 2x01 moves the recording there: %v", g)
	}
	if g := titles(Episode{2, 3}); !g["Bob a Bobek - 9 (by UgarE)"] {
		t.Errorf("the recording without a name follows its release, 3 off: %v (all %v)", g, groups)
	}
	for ep := range groups {
		for title := range titles(ep) {
			if title == "Bob a Bobek S01E02 Stěhují CZ" || title == "Bob a Bobek S01E03 V restauraci CZ" {
				t.Errorf("the older series is left out, %q is at %v", title, ep)
			}
		}
	}
	if len(notes) != 1 {
		t.Errorf("one note on the left out release, got %q", notes)
	}
}

func TestRemapByNamesLeavesRecordingsWithoutTheNamesOfTheDatabaseAlone(t *testing.T) {
	cf := Want{Name: "M*A*S*H", EpNames: map[Episode]string{{1, 1}: "Pilot", {1, 2}: "Zakázané ovoce", {1, 3}: "Žádná sláva", {1, 4}: "Generál"}}
	groups := map[Episode][]Result{
		{1, 2}: {{URL: "a", Title: "M*A*S*H S01E02 To Market, To Market CZ"}},
		{1, 3}: {{URL: "b", Title: "M*A*S*H S01E03 Requiem for a Lightweight CZ"}},
		{1, 4}: {{URL: "c", Title: "M*A*S*H S01E04 Chief Surgeon Who? CZ"}},
	}
	if notes := remapByNames(remapClient(), cf, []string{"M*A*S*H"}, groups); len(notes) != 0 || len(groups) != 3 || len(groups[Episode{1, 3}]) != 1 {
		t.Errorf("English names against Czech ones tell nothing: %v %v", notes, groups)
	}
}

func TestDistinctNamesIgnoresASignature(t *testing.T) {
	var names []string
	for range 20 {
		names = append(names, "chmeli")
	}
	if n := distinctNames(names); n != 0 {
		t.Errorf("a signature is not a name: %d", n)
	}
	if n := distinctNames([]string{"na mesici", "v arene", "v arene", "amazonka"}); n != 3 {
		t.Errorf("three names, one in two copies: %d", n)
	}
}
