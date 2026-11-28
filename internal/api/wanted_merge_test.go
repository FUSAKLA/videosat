package api

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"videosat/internal/importer"
	"videosat/internal/importer/prehraj"
)

func TestMergeFoundKeepsWhatThePageGaveAndAddsWhatTheRequestSets(t *testing.T) {
	found := importer.Wanted{Want: prehraj.Want{Name: "Doručovací služba čarodějky Kiki", Kind: "film", Aka: []string{"Kiki's Delivery Service"}, Year: 1989,
		Desc: "Popis z ČSFD.", Eps: "7,6", MinMin: 62, CSFD: 84, Link: "https://www.csfd.cz/film/28675-x/"}}
	given := importer.Wanted{Want: prehraj.Want{Name: "Kiki", Title: "Kiki", Aka: []string{"kiki's delivery service", "Majo no takkjúbin"}, Tags: []string{"animovaný"}, Dub: true}}

	got := mergeFound(found, given)
	assert.Equal(t, "Kiki", got.Name, "what the request names is searched for")
	assert.Equal(t, "Kiki", got.Title)
	assert.Equal(t, []string{"Kiki's Delivery Service", "Doručovací služba čarodějky Kiki", "Majo no takkjúbin"}, got.Aka,
		"the names are added together, the name of the page is one of them, none twice")
	assert.Equal(t, "Popis z ČSFD.", got.Desc, "an empty value of the request does not wipe the description")
	assert.Equal(t, "7,6", got.Eps, "nor the episode counts")
	assert.Equal(t, 62, got.MinMin)
	assert.Equal(t, 84, got.CSFD)
	assert.Equal(t, "https://www.csfd.cz/film/28675-x/", got.Link)
	assert.Equal(t, []string{"animovaný"}, got.Tags)
	assert.True(t, got.Dub)
	assert.Equal(t, 1989, got.Year)

	got = mergeFound(found, importer.Wanted{Want: prehraj.Want{Year: 1990, Eps: "13"}})
	assert.Equal(t, 1990, got.Year, "what the request sets wins")
	assert.Equal(t, "13", got.Eps)
	assert.Equal(t, "Doručovací služba čarodějky Kiki", got.Name)
}
