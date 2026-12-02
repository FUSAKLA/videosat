package prehraj

import (
	"net/http"
	"strings"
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

func TestOtherSeriesOnlyWhenTheNameOfTheSeriesDiffers(t *testing.T) {
	stats := map[string]*releaseStats{
		"smoulove|se|":                {total: 1162, named: 25}, // the main release, names on a few recordings only
		"talespin|se|1080p cz dabing": {total: 30, named: 27},   // the same series under its other name, English names
		"rozpravkova jazda|se|sk":     {total: 9, named: 9},     // another name, nothing tells it is another series
		"|none|":                      {total: 31, named: 31},   // no marker: not a release
		"jak vycvicit draky zavod na hreben|se|cz dabing": {total: 4, named: 4}, // a longer name of the series: another series
		"jak vycvicit draky|se|cz dabing":                 {total: 90, named: 90, matched: 60},
		"bob a bobek|se|cz":                               {total: 20, named: 20}, // the start of the name of a release the database knows
		"bob a bobek na cestach|se|cz":                    {total: 40, named: 40, matched: 30},
	}
	got := otherSeries(stats, []string{"Šmoulové", "Letohrátky", "TaleSpin", "Jak vycvičit draky", "Bob a Bobek"})
	want := map[string]bool{"jak vycvicit draky zavod na hreben|se|cz dabing": true, "bob a bobek|se|cz": true}
	if len(got) != len(want) {
		t.Errorf("other series: %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("%q is another series", k)
		}
	}
}

func TestPreferNamedTakesTheRecordingsWithTheNameOfTheEpisode(t *testing.T) {
	// Ferda Mravenec: the release "01xNN TV serial 1984" is numbered otherwise and has no names; other recordings have the names
	cf := Want{Name: "Ferda Mravenec", EpMin: 24, EpNames: map[Episode]string{
		{1, 1}: "Jak se Beruška topila", {1, 2}: "Jak se šly ploštice koupat", {1, 3}: "Jak Ferda neměl deštník", {1, 4}: "O Broukovi Pytlíkovi",
		{1, 15}: "Jak Ferda sloužil u potápnice",
	}}
	groups := map[Episode][]Result{
		{1, 1}:  {{URL: "u1", Title: "Ferda Mravenec 01x01 TV serial 1984 CZ", Dur: 1470}, {URL: "n1", Title: "Ferda Mravenec - S1E1 Jak Se Beruška Topila CS", Dur: 1473}},
		{1, 2}:  {{URL: "n2", Title: "Ferda Mravenec S1E2 Jak se šly ploštice koupat", Dur: 1460}},
		{1, 3}:  {{URL: "u3", Title: "Ferda Mravenec 01x03 TV serial 1984 CZ", Dur: 1490}},
		{1, 4}:  {{URL: "n4", Title: "Ferda Mravenec S1E4 O Broukovi Pytlíkovi", Dur: 1450}},
		{1, 15}: {{URL: "u15", Title: "Ferda Mravenec 01x15 TV serial 1984 CZ", Dur: 1003}},
	}
	c, _ := testClient(func(*http.Request) string { return "<html></html>" })
	preferNamed(c, cf, []string{"Ferda Mravenec"}, groups, poolOf(groups))
	if g := groups[Episode{1, 1}]; len(g) != 1 || g[0].URL != "n1" {
		t.Errorf("1x01 has only the recording with its name: %v", g)
	}
}

func TestPreferNamedLooksUpByTheNameWhenTheSiteHasNames(t *testing.T) {
	c, n := testClient(func(r *http.Request) string {
		if strings.Contains(r.URL.Path, "Jak Ferda neměl deštník") && !strings.Contains(r.URL.RawQuery, "page=") {
			return result("3", "/ferda-mravenec-e03-jak-ferda-nemel-destnik/aaaaaaaaaaaa", "Ferda.Mravenec.E03.Jak.Ferda.neměl.deštník.TVRip", "00:24:37")
		}
		return "<html></html>"
	})
	cf := Want{Name: "Ferda Mravenec", EpMin: 24, EpNames: map[Episode]string{
		{1, 1}: "Jak se Beruška topila", {1, 2}: "Jak se šly ploštice koupat", {1, 3}: "Jak Ferda neměl deštník", {1, 4}: "O Broukovi Pytlíkovi",
		{1, 15}: "Jak Ferda sloužil u potápnice",
	}}
	groups := map[Episode][]Result{
		{1, 1}:  {{URL: "n1", Title: "Ferda Mravenec - S1E1 Jak Se Beruška Topila CS", Dur: 1473}},
		{1, 2}:  {{URL: "n2", Title: "Ferda Mravenec S1E2 Jak se šly ploštice koupat", Dur: 1460}},
		{1, 3}:  {{URL: "u3", Title: "Ferda Mravenec 01x03 TV serial 1984 CZ", Dur: 1490}},
		{1, 4}:  {{URL: "n4", Title: "Ferda Mravenec S1E4 O Broukovi Pytlíkovi", Dur: 1450}},
		{1, 15}: {{URL: "u15", Title: "Ferda Mravenec 01x15 TV serial 1984 CZ", Dur: 1003}},
	}
	preferNamed(c, cf, []string{"Ferda Mravenec"}, groups, poolOf(groups))
	if g := groups[Episode{1, 3}]; len(g) != 1 || !strings.Contains(g[0].Title, "deštník") {
		t.Errorf("1x03 is found by its name, the numbered recording goes: %v", g)
	}
	if g := groups[Episode{1, 15}]; len(g) != 1 || g[0].URL != "u15" {
		t.Errorf("nothing with the name of 1x15: the numbered recording stays: %v", g)
	}
	if *n != 2 {
		t.Errorf("only the two episodes without a named recording are looked up, %d requests", *n)
	}

	// recordings without names (Bubáci S01E19 1080p): no query, the numbers stay
	c2, n2 := testClient(func(*http.Request) string { return "<html></html>" })
	plain := map[Episode][]Result{{1, 1}: {{URL: "a", Title: "Ferda Mravenec S01E01 1080p"}}, {1, 2}: {{URL: "b", Title: "Ferda Mravenec S01E02 1080p"}}}
	preferNamed(c2, cf, []string{"Ferda Mravenec"}, plain, poolOf(plain))
	if *n2 != 0 || len(plain[Episode{1, 1}]) != 1 {
		t.Errorf("no names on the site: nothing is looked up (%d requests), nothing changes: %v", *n2, plain)
	}
}

func TestHasEpisodeNameTakesTheStartOfALongName(t *testing.T) {
	if !hasEpisodeName("Ferda Mravenec - Jak zůstali mravenečník s hadem o hladu", "Jak zůstali mravenečník s hadem o hladu, a jak se Pytlík topil") {
		t.Error("the first five words of a long name are enough")
	}
	if hasEpisodeName("Ferda Mravenec 01x07 TV serial 1984 CZ", "Jak dostal koník nový domek") {
		t.Error("a recording without the name has not got it")
	}
}

func poolOf(groups map[Episode][]Result) map[string]Result {
	out := map[string]Result{}
	for _, rs := range groups {
		for _, r := range rs {
			out[r.URL] = r
		}
	}
	return out
}

func TestMainReleaseFillsItsGapsFromTheOthers(t *testing.T) {
	r := func(url, title string, dur int) Result { return Result{URL: url, Title: title, Dur: dur, MB: 300} }
	groups := map[Episode][]Result{
		{1, 1}: {r("a1", "Pingu S01E01 CZ 720p", 300), r("b1", "CZ_Pingu_S01E01_Chmeli 1080p", 300)},
		{1, 2}: {r("a2", "Pingu S01E02 CZ 720p", 300), r("b2", "CZ_Pingu_S01E02_Chmeli 1080p", 300)},
		{1, 3}: {r("a3", "Pingu S01E03 CZ 720p", 300)},
		{1, 4}: {r("b4", "CZ_Pingu_S01E04_Chmeli 1080p", 300)},
		{1, 5}: {r("a5", "Pingu S01E05 CZ 720p", 120), r("b5", "CZ_Pingu_S01E05_Chmeli 1080p", 300)}, // the main release has it cut
	}
	cf := Want{Name: "Pingu", EpLen: 5}
	main := mainReleases(groups, cf, nil)
	if main[1] != releaseKey("Pingu S01E01 CZ 720p") {
		t.Fatalf("the release with 4 of 5 episodes is the main one, not the one with 3 in a better picture: %v", main)
	}
	pick := func(ep Episode) string { return rankWithin(groups[ep], main[1], cf, 300)[0].URL }
	if got := pick(Episode{1, 1}); got != "a1" {
		t.Errorf("1x01 from the main release: %s", got)
	}
	if got := pick(Episode{1, 4}); got != "b4" {
		t.Errorf("1x04 fills the gap from another release: %s", got)
	}
	if got := pick(Episode{1, 5}); got != "b5" {
		t.Errorf("a cut copy of the main release does not win: %s", got)
	}
}
