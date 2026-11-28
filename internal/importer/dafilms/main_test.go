package dafilms

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
)

func TestParseListing(t *testing.T) {
	b, _ := os.ReadFile("testdata/list.html")
	got := parseListing(b, "https://dafilms.cz/junior/film?junior=LP")
	if len(got) != 2 || got[0].ID != 16775 || got[1].ID != 18134 {
		t.Fatalf("wrong links: %+v", got)
	}
	if got[0].URL != "https://dafilms.cz/junior/film/16775-pat-a-mat-dvere?junior=LP" {
		t.Fatalf("URL: %s", got[0].URL)
	}
}

func TestParseFilm(t *testing.T) {
	b, _ := os.ReadFile("testdata/film.html")
	f := parseFilm(b, "https://dafilms.cz/junior/film/18165-pavouk-lukas-15?junior=LP")
	if f.ID != 18165 || f.Name != "Pavouk Lukáš 15" {
		t.Fatalf("id/name: %d %q", f.ID, f.Name)
	}
	if f.RuntimeMin != 35 || f.Year != 2021 {
		t.Fatalf("runtime/year: %d %d", f.RuntimeMin, f.Year)
	}
	if f.AudioLang != "cs" || len(f.Directors) != 2 {
		t.Fatalf("language/directors: %q %v", f.AudioLang, f.Directors)
	}
	if !strings.HasSuffix(f.ImageURL, "Pavouk_Lukas15.jpg?v=1748352263") {
		t.Fatalf("image: %s", f.ImageURL)
	}
	if !strings.Contains(f.Description, "pavoučkovi") {
		t.Fatalf("popis: %q", f.Description)
	}
	if len(f.Review) != 0 {
		t.Fatalf("review: %v", f.Review)
	}
}

func films(names ...string) []Film {
	var out []Film
	for i, n := range names {
		out = append(out, Film{ID: i + 1, Name: n, URL: "https://x/" + n, RuntimeMin: 10 + i, ImageURL: "i"})
	}
	return out
}

func TestGrouping(t *testing.T) {
	fs := films("Pat a Mat: Dveře", "Pat a Mat: Střecha", "Pavouk Lukáš 15", "Pavouk Lukáš 2",
		"Růžový kód", "Krtek a auto", "Krtek a raketa", "Dobrou noc")
	ts := GroupFilms(fs, nil, 2)
	by := map[string]Title{}
	for _, tt := range ts {
		by[tt.Name] = tt
	}
	if s := by["Pat a Mat"]; s.Type != "series" || len(s.Seasons[0].Episodes) != 2 {
		t.Fatalf("Pat a Mat: %+v", s)
	}
	pl := by["Pavouk Lukáš"]
	if pl.Type != "series" || pl.Seasons[0].Episodes[0].Number != 2 || pl.Seasons[0].Episodes[1].Number != 15 {
		t.Fatalf("Pavouk: %+v", pl)
	}
	if k := by["Krtek"]; k.Type != "series" || k.Meta.Confidence != "low" {
		t.Fatalf("Krtek: %+v", k)
	}
	if by["Růžový kód"].Type != "film" || by["Dobrou noc"].Type != "film" {
		t.Fatalf("standalone: %+v", ts)
	}
}

func TestOverrides(t *testing.T) {
	fs := films("Pat a Mat: Dveře", "Pat a Mat: Střecha")
	ts := GroupFilms(fs, map[int]string{1: "", 2: ""}, 2)
	if len(ts) != 2 || ts[0].Type != "film" {
		t.Fatalf("%+v", ts)
	}
}

func TestSmallGroupsStayStandaloneFilms(t *testing.T) {
	names := []string{"Ovečka Shaun ve filmu", "Ovečka Shaun ve filmu: Farmageddon",
		"Pan Karton: A", "Pan Karton: B", "Pan Karton: C", "Pan Karton: D"}
	by := map[string]Title{}
	for _, tt := range GroupFilms(films(names...), nil, DefaultMinSeries) {
		by[tt.Name] = tt
	}
	if by["Ovečka Shaun ve filmu"].Type != "film" || by["Ovečka Shaun ve filmu: Farmageddon"].Type != "film" {
		t.Fatalf("the pair should stay films (below the threshold %d): %+v", DefaultMinSeries, by)
	}
	if s := by["Pan Karton"]; s.Type != "series" || len(s.Seasons[0].Episodes) != 4 {
		t.Fatalf("four episodes are a series: %+v", s)
	}
}

func TestOverrideForcesSeriesBelowThreshold(t *testing.T) {
	ts := GroupFilms(films("Pat a Mat: Dveře", "Pat a Mat: Střecha"), map[int]string{1: "Pat a Mat", 2: "Pat a Mat"}, DefaultMinSeries)
	if len(ts) != 1 || ts[0].Type != "series" {
		t.Fatalf("an override forces a series even below the threshold: %+v", ts)
	}
}

func TestSkip(t *testing.T) {
	if skipReason("Pat a Mat – Making of") == "" || skipReason("Junior Chats: Anna") == "" {
		t.Fatal("should have been skipped")
	}
	if skipReason("Pat a Mat: Dveře") != "" {
		t.Fatal("should not have been skipped")
	}
}

func TestRobots(t *testing.T) {
	r := parseRobots("User-agent: *\nDisallow: /private\nAllow: /private/ok\nDisallow: /*.pdf$\nCrawl-delay: 3\n")
	if r.Allowed("/private/x") || !r.Allowed("/private/ok/1") || r.Allowed("/a/b.pdf") || !r.Allowed("/junior/film") {
		t.Fatal("robots pravidla")
	}
	if r.CrawlDelay.Seconds() != 3 {
		t.Fatal("crawl-delay")
	}
}

func TestShrinkPoster(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for y := 0; y < 1080; y++ {
		for x := 0; x < 1920; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	out, err := shrinkPoster(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, _ := image.DecodeConfig(bytes.NewReader(out))
	if cfg.Width != 1200 || cfg.Height != 675 || len(out) > maxPosterBytes {
		t.Fatalf("%dx%d %d B", cfg.Width, cfg.Height, len(out))
	}
}

func TestNaturalLess(t *testing.T) {
	if !naturalLess("Díl 2", "Díl 10") || naturalLess("Díl 10", "Díl 2") {
		t.Fatal("natural ordering")
	}
}

func TestParseFilmNameAndCsfdURL(t *testing.T) {
	const pageURL = "https://dafilms.cz/junior/film/19135-netopyrek-nik?junior=LP"
	tests := []struct {
		name     string
		html     string
		wantName string
		wantCsfd string
	}{
		{
			name:     "strips dafilms.cz title suffix and finds csfd link",
			html:     `<meta property="og:title" content="Netopýrek Nik  | filmy online - dafilms.cz"><a href="https://www.csfd.cz/film/1223253" target="_blank">ČSFD</a>`,
			wantName: "Netopýrek Nik",
			wantCsfd: "https://www.csfd.cz/film/1223253",
		},
		{
			name:     "keeps dashes inside the title",
			html:     `<meta property="og:title" content="Krtek - Cesta kolem světa | filmy online - dafilms.cz">`,
			wantName: "Krtek - Cesta kolem světa",
		},
		{
			name:     "ignores csfd links that are not films",
			html:     `<meta property="og:title" content="Film"><a href="https://www.csfd.cz/tvurce/1234">Režisér</a>`,
			wantName: "Film",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := parseFilm([]byte(tt.html), pageURL)
			if f.Name != tt.wantName || f.CsfdURL != tt.wantCsfd {
				t.Fatalf("name=%q csfd=%q", f.Name, f.CsfdURL)
			}
		})
	}
}

func TestIsBotChallenge(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"anubis challenge page", `<title>Ujišťujeme se, že nejste robot!</title><link href="/.within.website/x/xess/xess.min.css">`, true},
		{"regular page", `<html><title>Film</title></html>`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBotChallenge([]byte(tt.body)); got != tt.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}
