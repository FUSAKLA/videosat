package serialzone

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// row is an episode as the list shows it (a hand-made copy of the markup).
func row(code, name, orig, year string) string {
	return `<div class="subs"><div class="r1"><a class="suname" href="https://example.org/x/"><h2 class="greytext"><span class="sunr" title="">` + code +
		`</span> ` + name + ` <span class="font12">(` + orig + `)</span></h2></a><a class="sudate2" href="https://example.org/x/" title="Původní premiéra: v roce ` + year +
		`"><span class="sudate greytext">19.&nbsp;10.&nbsp;2016</span></a></div></div>`
}

func TestParseReadsTheEpisodesBySeason(t *testing.T) {
	page := `<div class="season-head" id="serie-1">` + row("01&times;01", "Jak se Beruška topila", "Die abenteuerliche Rettung", "1984") +
		row("01&times;02", "Jak se šly ploštice koupat", "Die Gefahr an der Mühle", "1984") +
		`<div class="season-head" id="serie-2">` + row("02&times;01", "O tajemné neznámé lodi", "Das geheimnisvolle Schiff", "1987")
	assert.Equal(t, []Episode{{1, 1, "Jak se Beruška topila"}, {1, 2, "Jak se šly ploštice koupat"}, {2, 1, "O tajemné neznámé lodi"}}, Parse(page))
	assert.Equal(t, 1984, firstYear(page))

	head := `<div class="season-head" id="serie-1"><div class="shh"><div class="sn2">1.</div>série</div><div class="font11" style="margin-left: auto;order: 2;">~ 10 hod. 50 min.</div></div>`
	eps := make([]Episode, 26)
	for i := range eps {
		eps[i] = Episode{Season: 1, Number: i + 1, Name: "x"}
	}
	assert.Equal(t, 25, episodeMin(head, eps), "650 minutes of 26 episodes")
}

func TestEpisodesChecksTheYear(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/serial/ferda-mravenec/epizody/" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(row("01&times;01", "Jak se Beruška topila", "Die abenteuerliche Rettung", "1984")))
	}))
	defer srv.Close()
	c := NewClient()
	c.Base, c.Pause = srv.URL, 0
	ctx := context.Background()

	list, err := c.Episodes(ctx, "ferda-mravenec", 1984)
	require.NoError(t, err)
	assert.Len(t, list.Episodes, 1)

	_, err = c.Episodes(ctx, "ferda-mravenec", 1942)
	assert.True(t, errors.Is(err, ErrNotFound), "another series of the name: %v", err)

	_, err = c.Episodes(ctx, "pat-a-mat", 0)
	assert.True(t, errors.Is(err, ErrNotFound))

	_, err = c.Episodes(ctx, "../admin", 0)
	assert.True(t, errors.Is(err, ErrNotFound), "only an address of a series")
}
