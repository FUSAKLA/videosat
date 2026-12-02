package importer

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"videosat/internal/importer/serialzone"
	"videosat/internal/model"
)

func seriesOf(lens ...[]int) model.Title {
	t := model.Title{Type: model.TypeSeries}
	for i, season := range lens {
		se := model.Season{Number: i + 1}
		for j, l := range season {
			se.Episodes = append(se.Episodes, model.Episode{Number: j + 1, URL: "https://prehraj.to/x/" + string(rune('a'+i)) + string(rune('a'+j)), RuntimeMin: ptr(l)})
		}
		t.Seasons = append(t.Seasons, se)
	}
	return t
}

func TestCatalogYardstick(t *testing.T) {
	// the catalog has as many seasons as the database: its counts stay, the length is the one of the title's episodes
	expect, epMin, _ := catalogYardstick(seriesOf([]int{7, 7, 8}, []int{7, 6}), []int{3, 2}, 10)
	assert.Equal(t, []int{3, 2}, expect)
	assert.Equal(t, 7, epMin)

	// two seasons of what the database calls one (Maxipes Fík): the counts would cut the second one off
	expect, epMin, why := catalogYardstick(seriesOf([]int{7, 7}, []int{7, 7}), []int{13}, 0)
	assert.Nil(t, expect)
	assert.Equal(t, 7, epMin)
	assert.Contains(t, why, "2 seasons")

	// compilations among the episodes (Bořek stavitel): no length is the one of an episode
	_, epMin, _ = catalogYardstick(seriesOf([]int{30, 60, 61, 80}), []int{13}, 10)
	assert.Equal(t, 0, epMin)

	// an empty title (episodes known by name only) leaves the database as it is
	grey := model.Title{Type: model.TypeSeries, Seasons: []model.Season{{Number: 1, Episodes: []model.Episode{{Number: 1}}}}}
	expect, epMin, why = catalogYardstick(grey, []int{13}, 9)
	assert.Equal(t, []int{13}, expect)
	assert.Equal(t, 9, epMin)
	assert.Empty(t, why)
}

func TestCountsOf(t *testing.T) {
	assert.Equal(t, []int{7, 6}, countsOf("7,6"))
	assert.Nil(t, countsOf(""))
	assert.Nil(t, countsOf("7,x"))
	assert.Nil(t, countsOf("7,0"))
}

func TestListCountsReadsTheSeasonsOfSerialZone(t *testing.T) {
	list := serialzone.List{Episodes: []serialzone.Episode{{Season: 1, Number: 1}, {Season: 1, Number: 26}, {Season: 2, Number: 26}}}
	assert.Equal(t, []int{26, 26}, listCounts(list))
	assert.Nil(t, listCounts(serialzone.List{Episodes: []serialzone.Episode{{Season: 2, Number: 3}}}), "no season 1")
}
