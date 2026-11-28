package importer

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/importer/prehraj"
	"videosat/internal/importer/titles"
)

func unnumberedJob(names ...string) *job {
	var eps []titles.Episode
	var ids []int
	var recs []prehraj.Result
	for i, n := range names {
		eps = append(eps, titles.Episode{Number: i + 1, Name: n, URL: "https://x/" + n})
		ids = append(ids, 100+i)
		recs = append(recs, prehraj.Result{Title: n})
	}
	return &job{
		w:     Wanted{Want: prehraj.Want{Name: "Hurvínek", Kind: "series"}},
		title: titles.Title{Seasons: []titles.Season{{Number: 1, Episodes: eps}}, Meta: &titles.Meta{FilmIDs: ids, Review: []string{prehraj.UnnumberedReview}}},
		recs:  recs,
	}
}

func TestRecordingsWithoutNumbersAreNumberedByTheListOfEpisodes(t *testing.T) {
	// alphabetical: the order the importer makes without numbers
	j := unnumberedJob("Domácí kutil", "Hlavou rodiny", "Kam dnes večer")
	list := map[int]map[int]string{1: {1: "Kam dnes večer", 2: "Hurvínek hlavou rodiny", 3: "Domácí kutil", 4: "Cirkus"}}
	require.True(t, renumberByNames(j, list))
	var got []string
	for _, e := range j.title.Seasons[0].Episodes {
		got = append(got, strconv.Itoa(e.Number)+" "+e.Name)
	}
	assert.Equal(t, []string{"1 Kam dnes večer", "2 Hlavou rodiny", "3 Domácí kutil"}, got, "numbered by the list, in that order")
	assert.Equal(t, []int{102, 101, 100}, j.title.Meta.FilmIDs, "the ids of the films follow the episodes")
	assert.Equal(t, "Kam dnes večer", j.recs[0].Title)
	assert.Empty(t, j.title.Meta.Review, "nothing is left for the owner to check")
}

func TestNumberingByNamesLeavesTheOrderWhenSomethingDoesNotMatch(t *testing.T) {
	j := unnumberedJob("Domácí kutil", "Zcela jiný pořad")
	list := map[int]map[int]string{1: {1: "Kam dnes večer", 3: "Domácí kutil"}}
	assert.False(t, renumberByNames(j, list), "one recording is not in the list")
	assert.Equal(t, 1, j.title.Seasons[0].Episodes[0].Number, "the alphabetical order stays")
	assert.Equal(t, []string{prehraj.UnnumberedReview}, j.title.Meta.Review, "and the note for the owner")

	two := unnumberedJob("Domácí kutil", "Domácí kutil 2")
	assert.False(t, renumberByNames(two, map[int]map[int]string{1: {1: "Domácí kutil"}}), "two recordings for one episode of the list")
}

func TestApplyShowKeepsTheSeasonsOfTheCatalog(t *testing.T) {
	through := func() *job {
		var eps []titles.Episode
		for n := 1; n <= 26; n++ {
			eps = append(eps, titles.Episode{Number: n, Name: "Díl " + strconv.Itoa(n), URL: "https://x/" + strconv.Itoa(n)})
		}
		return &job{title: titles.Title{Type: "series", Seasons: []titles.Season{{Number: 1, Episodes: eps}}, Meta: &titles.Meta{}}}
	}
	// Krysáci: ČSFD has 2 seasons of 13, the catalog one of 26 numbered through
	j := through()
	j.catalogSeasons = 1
	notes := applyShow(j, "ČSFD", map[int]int{1: 13, 2: 13}, nil)
	assert.Len(t, j.title.Seasons, 1, "the catalog has one season: the numbering stays")
	assert.Empty(t, notes)

	// a new title takes the seasons of the database
	j = through()
	applyShow(j, "ČSFD", map[int]int{1: 13, 2: 13}, nil)
	assert.Len(t, j.title.Seasons, 2)
}
