package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func ptr[T any](v T) *T { return &v }

func TestBandOfBoundaries(t *testing.T) {
	tests := []struct {
		name string
		min  *int
		want uint8
	}{
		{"unknown runtime matches no band", nil, 0},
		{"15 minutes is short", ptr(15), BandShort},
		{"30 minutes is still short", ptr(30), BandShort},
		{"31 minutes is long", ptr(31), BandLong},
		{"90 minutes is long", ptr(90), BandLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, BandOf(tt.min)) })
	}
}

func TestSeriesBandsUnionOfEpisodes(t *testing.T) {
	s := Title{Type: TypeSeries, Seasons: []Season{{Episodes: []Episode{{RuntimeMin: ptr(10)}, {RuntimeMin: ptr(90)}, {}}}}}
	assert.Equal(t, BandShort|BandLong, s.Bands())
}

func TestSourceOf(t *testing.T) {
	tests := map[string]string{
		"https://prehraj.to/video/1":     "prehrajto",
		"https://www.prehraj.to/video/1": "prehrajto",
		"https://dafilms.cz/film/1":      "dafilms",
		"https://dafilms.com/film/1":     "dafilms",
		"https://example.org/x":          "other",
		"https://notprehraj.to/x":        "other",
	}
	for u, want := range tests {
		assert.Equal(t, want, SourceOf(u), u)
	}
}

func TestNormalizeTag(t *testing.T) {
	assert.Equal(t, "před spaním", NormalizeTag("  Před   SPANÍM "))
}

func TestFoldRemovesDiacritics(t *testing.T) {
	assert.Equal(t, "zviratka", Fold("Zvířátka"))
}

func valid() TitleInput {
	return TitleInput{Type: TypeFilm, Name: "Film", URL: ptr("https://example.org/a"), RuntimeMin: ptr(80)}
}

func TestTitleValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*TitleInput)
		field  string // empty = valid
	}{
		{"valid film", func(*TitleInput) {}, ""},
		{"empty name", func(in *TitleInput) { in.Name = " " }, "name"},
		{"name too long", func(in *TitleInput) { in.Name = strings.Repeat("a", 201) }, "name"},
		{"bad type", func(in *TitleInput) { in.Type = "x" }, "type"},
		{"year too low", func(in *TitleInput) { in.Year = ptr(1700) }, "year"},
		{"age too high", func(in *TitleInput) { in.AgeMin = ptr(19) }, "age_min"},
		{"bad language", func(in *TitleInput) { in.AudioLang = ptr("cze") }, "audio_lang"},
		{"runtime zero", func(in *TitleInput) { in.RuntimeMin = ptr(0) }, "runtime_min"},
		{"csfd over 100", func(in *TitleInput) { in.CsfdPercent = ptr(101) }, "csfd_percent"},
		{"missing url", func(in *TitleInput) { in.URL = nil }, "url"},
		{"ftp url", func(in *TitleInput) { in.URL = ptr("ftp://x/y") }, "url"},
		{"series with url", func(in *TitleInput) { in.Type = TypeSeries }, "url"},
		{"too many tags", func(in *TitleInput) {
			for i := 0; i < 21; i++ {
				in.Tags = append(in.Tags, strings.Repeat("a", i+1))
			}
		}, "tags"},
		{"episode with a bad url", func(in *TitleInput) {
			in.Type, in.URL, in.RuntimeMin = TypeSeries, nil, nil
			in.Seasons = []SeasonInput{{Episodes: []EpisodeInput{{URL: "ftp://x"}}}}
		}, "seasons[0].episodes[0].url"},
		{"duplicate season numbers", func(in *TitleInput) {
			in.Type, in.URL, in.RuntimeMin = TypeSeries, nil, nil
			in.Seasons = []SeasonInput{{Number: ptr(1)}, {Number: ptr(1)}}
		}, "seasons[1].number"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := valid()
			tt.mutate(&in)
			in.Normalize()
			fe := in.Validate()
			if tt.field == "" {
				assert.Empty(t, fe)
				return
			}
			assert.Contains(t, fe, tt.field)
		})
	}
}

func TestNormalizeDedupesTagsAndLangs(t *testing.T) {
	in := valid()
	in.Tags = []string{"Pohádky", " pohádky ", ""}
	in.SubtitleLangs = []string{"CS", "cs", "en"}
	in.Normalize()
	assert.Equal(t, []string{"pohádky"}, in.Tags)
	assert.Equal(t, []string{"cs", "en"}, in.SubtitleLangs)
}

func TestPrehrajToAndPrehrajtoCzAreTheSameSource(t *testing.T) {
	for _, u := range []string{"https://prehraj.to/x/1", "https://prehrajto.cz/x/1", "https://www.prehrajto.cz/x/1", "https://cdn.prehraj.to/y"} {
		assert.Equal(t, "prehrajto", SourceOf(u), u)
	}
	assert.Equal(t, SourceOther, SourceOf("https://example.org/prehraj.to"))
	assert.False(t, IsPrehrajHost("evilprehraj.to"), "only the domain and its subdomains")
}
