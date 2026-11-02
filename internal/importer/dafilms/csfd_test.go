package dafilms

import (
	"reflect"
	"testing"
)

func TestParseCsfd(t *testing.T) {
	tests := []struct {
		name string
		html string
		want CsfdInfo
	}{
		{
			name: "genres, rating and age restriction",
			html: `<div class="genres"><a href="/zanry/3-animovany/">Animovaný</a> <span class="bullet"></span> <a href="/zanry/11-dobrodruzny/">Dobrodružný</a> <span class="bullet"></span> Rodinný</div>
<div class="film-rating-average">
	76%
</div>
<div class="age-restriction"><p>
	Mládeži přístupný
</p></div>`,
			want: CsfdInfo{FilmID: 7, URL: "u", Genres: []string{"Animovaný", "Dobrodružný", "Rodinný"}, RatingPct: 76, AgeRestrict: "Mládeži přístupný"},
		},
		{
			name: "missing fields are reported for review",
			html: `<html></html>`,
			want: CsfdInfo{FilmID: 7, URL: "u", Review: []string{"genres", "rating_pct"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseCsfd([]byte(tt.html), 7, "u"); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCsfdAgeMin(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"Mládeži přístupný", 0},
		{"Nevhodné pro děti do 12 let", 12},
		{"Nepřístupné do 15 let", 15},
		{"Nepřístupné do 99 let", 0},
		{"", 0},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			if got := csfdAgeMin(tt.text); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMergeCsfd(t *testing.T) {
	films := []Film{{ID: 1, AgeMin: 3}, {ID: 2}, {ID: 3}}
	mergeCsfd(films, []CsfdInfo{
		{FilmID: 1, Genres: []string{"Animovaný"}, AgeRestrict: "Nevhodné pro děti do 12 let"},
		{FilmID: 2, Genres: []string{"Rodinný"}, AgeRestrict: "Nevhodné pro děti do 12 let"},
	})
	if films[0].AgeMin != 3 || films[1].AgeMin != 12 || films[2].Genres != nil {
		t.Fatalf("%+v", films)
	}
	got := genreTags(films...)
	if !reflect.DeepEqual(got, []string{"animovaný", "rodinný"}) {
		t.Fatalf("tags: %v", got)
	}
}
