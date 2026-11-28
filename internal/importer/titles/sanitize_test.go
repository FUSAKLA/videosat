package titles

import (
	"strings"
	"testing"
)

func ip(n int) *int { return &n }

func TestCleanLine(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"collapses spaces and trims", "  Jak zvířata vidí město  (bonus Planeta Praha) ", "Jak zvířata vidí město (bonus Planeta Praha)"},
		{"non-breaking and zero-width", "A" + string(rune(0xa0)) + "B" + string(rune(0x200b)) + "C" + string(rune(0xfeff)) + " D", "A BC D"},
		{"html entities", "Tom &amp; Jerry &quot;5&quot;", `Tom & Jerry "5"`},
		{"html tags", "Ahoj <b>světe</b><br/>!", "Ahoj světe !"},
		{"control characters and tabs", "a\x00b\tc\n d", "ab c d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanLine(tt.in); got != tt.want {
				t.Errorf("cleanLine(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCleanMultilineKeepsParagraphs(t *testing.T) {
	got := cleanMultiline("První  věta.\r\n\r\n\r\nDruhý   odstavec.<br>Třetí.")
	want := "První věta.\nDruhý odstavec.\nTřetí."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestStripQuotes(t *testing.T) {
	tests := map[string]string{
		`"Prostě život"`:    "Prostě život",
		"„Prostě život“":    "Prostě život",
		"“Prostě život”":    "Prostě život",
		`Název "s citací"`:  `Název "s citací"`,
		`"A" a "B"`:         `"A" a "B"`,
		`"`:                 `"`,
		"Bez uvozovek":      "Bez uvozovek",
		`"Dvojitá "v" věc"`: `"Dvojitá "v" věc"`,
	}
	for in, want := range tests {
		if got := stripQuotes(in); got != want {
			t.Errorf("stripQuotes(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	got, cut := truncate(strings.Repeat("slovo ", 10), 20)
	if !cut || len([]rune(got)) > 20 || !strings.HasSuffix(got, "…") || strings.Contains(got, "slo…") && !strings.Contains(got, "slovo") {
		t.Errorf("truncate = %q (cut=%v)", got, cut)
	}
	if got, cut := truncate("krátké", 20); cut || got != "krátké" {
		t.Errorf("should not have truncated: %q", got)
	}
}

func TestSanitizeTitleFilm(t *testing.T) {
	tt := &Title{
		Type: "film", Name: ` "Prostě  život" `, Description: "Popis&nbsp;s <i>HTML</i>.",
		Year: ip(1700), AgeMin: ip(25), AudioLang: " CS ", URL: " https://dafilms.cz/junior/film/1 ", RuntimeMin: ip(900),
		Tags: []string{" Animovaný ", "animovaný", "", "Rodinný  film", strings.Repeat("x", 60)},
	}
	notes := SanitizeTitle(tt)
	if tt.Name != "Prostě život" || tt.Description != "Popis s HTML." {
		t.Errorf("text: %q / %q", tt.Name, tt.Description)
	}
	if tt.Year != nil || tt.AgeMin != nil || tt.RuntimeMin != nil {
		t.Errorf("values out of range should be omitted: %v %v %v", tt.Year, tt.AgeMin, tt.RuntimeMin)
	}
	if tt.AudioLang != "cs" || tt.URL != "https://dafilms.cz/junior/film/1" {
		t.Errorf("jazyk/URL: %q %q", tt.AudioLang, tt.URL)
	}
	if len(tt.Tags) != 3 || tt.Tags[0] != "animovaný" || tt.Tags[1] != "rodinný film" || len([]rune(tt.Tags[2])) != maxTagLen {
		t.Errorf("tags: %q", tt.Tags)
	}
	if len(notes) != 4 { // year, age, runtime, a truncated tag
		t.Errorf("notes: %q", notes)
	}
}

func TestSanitizeTitleInvalidInputsAreReported(t *testing.T) {
	tests := []struct {
		name string
		in   Title
		want string
	}{
		{"empty name", Title{Type: "film", URL: "https://x.cz/a"}, "prázdný název"},
		{"bad url", Title{Type: "film", Name: "F", URL: "ftp://x"}, "neplatný odkaz"},
		{"bad language", Title{Type: "film", Name: "F", URL: "https://x.cz/a", AudioLang: "cze"}, "není dvoupísmenný kód"},
		{"too long description", Title{Type: "film", Name: "F", URL: "https://x.cz/a", Description: strings.Repeat("a ", 1500)}, "popis zkrácen"},
		{"too many tags", Title{Type: "film", Name: "F", URL: "https://x.cz/a", Tags: manyTags(25)}, "ponecháno prvních 20"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			notes := SanitizeTitle(&tt.in)
			if !strings.Contains(strings.Join(notes, "|"), tt.want) {
				t.Errorf("notes %q do not contain %q", notes, tt.want)
			}
		})
	}
}

func manyTags(n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		out = append(out, strings.Repeat("t", i+1))
	}
	return out
}

func TestSanitizeSeriesDropsTitleLevelFieldsAndBadEpisodes(t *testing.T) {
	tt := &Title{
		Type: "series", Name: "Seriál", URL: "https://x.cz/serial", RuntimeMin: ip(10),
		Seasons: []Season{{Number: 1, Episodes: []Episode{
			{Number: 1, Name: "  Díl   1 ", URL: "https://x.cz/1", RuntimeMin: ip(11)},
			{Number: 2, Name: "Duplicita", URL: "https://x.cz/1"},
			{Number: 3, Name: "Špatný odkaz", URL: "nope"},
			{Number: 99999, Name: "Číslo", URL: "https://x.cz/4", RuntimeMin: ip(0)},
		}}},
	}
	notes := SanitizeTitle(tt)
	if tt.URL != "" || tt.RuntimeMin != nil {
		t.Errorf("a series should have neither URL nor runtime: %q %v", tt.URL, tt.RuntimeMin)
	}
	eps := tt.Seasons[0].Episodes
	if len(eps) != 2 || eps[0].Name != "Díl 1" || eps[1].Number != 0 || eps[1].RuntimeMin != nil {
		t.Errorf("epizody: %+v", eps)
	}
	joined := strings.Join(notes, "|")
	for _, want := range []string{"odkaz se opakuje", "neplatný odkaz", "délka 0 min"} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes %q do not contain %q", notes, want)
		}
	}
}

func TestSanitizeIsIdempotent(t *testing.T) {
	tt := &Title{Type: "film", Name: ` „Název“ `, URL: "https://x.cz/a", Tags: []string{"A  B"}}
	SanitizeTitle(tt)
	first := *tt
	if notes := SanitizeTitle(tt); len(notes) != 0 || tt.Name != first.Name || tt.Tags[0] != first.Tags[0] {
		t.Errorf("the second run changed the result: %+v %q", tt, notes)
	}
}
