package csfd

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The two pages were saved from the browser: the overview of the series Čtyřlístek and the page of its first season.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return b
}

func TestParseTitleOfASeries(t *testing.T) {
	sh, err := ParseTitle(fixture(t, "serial.html"), "https://www.csfd.cz/film/1479566-ctyrlistek/prehled/")
	require.NoError(t, err)
	assert.Equal(t, 1479566, sh.ID)
	assert.Equal(t, "https://www.csfd.cz/film/1479566-ctyrlistek/", sh.URL)
	assert.True(t, sh.Series)
	assert.Equal(t, "Čtyřlístek", sh.Name)
	assert.Equal(t, []string{"Lucky Four"}, sh.OtherNames)
	assert.Equal(t, 2024, sh.Year)
	assert.Equal(t, "Česko", sh.Country)
	assert.Equal(t, []string{"Animovaný", "Rodinný"}, sh.Genres)
	assert.Equal(t, []string{"Michal Žabka"}, sh.Directors)
	assert.Equal(t, 71, sh.Rating)
	assert.Contains(t, sh.Description, "Městečko Třeskoprsky")
	assert.NotContains(t, sh.Description, "<", "no markup in the description")
	assert.Equal(t, []string{"přátelství", "přátelé", "zvířata", "kamarádi", "dům", "podle komiksu"}, sh.Tags)
	require.Len(t, sh.Seasons, 2)
	assert.Equal(t, Season{Number: 1, URL: "https://www.csfd.cz/film/1479566-ctyrlistek/1479567-serie-1/prehled/", Year: 2024, Episodes: 7}, sh.Seasons[0])
	assert.Equal(t, Season{Number: 2, URL: "https://www.csfd.cz/film/1479566-ctyrlistek/1786418-serie-2/prehled/", Year: 2026, Episodes: 6}, sh.Seasons[1])
}

func TestParseTitleOfAFilm(t *testing.T) {
	sh, err := ParseTitle(fixture(t, "film.html"), "https://www.csfd.cz/film/235922-alenka-v-risi-divu/prehled/")
	require.NoError(t, err)
	assert.False(t, sh.Series, "a film has no season list and no \"(seriál)\" mark")
	assert.Equal(t, "Alenka v říši divů", sh.Name)
	assert.Equal(t, []string{"Alice in Wonderland", "Alica v krajine zázrakov"}, sh.OtherNames, "each name once, without the \"více\" button")
	assert.Equal(t, 2010, sh.Year)
	assert.Equal(t, 104, sh.Runtime)
	assert.Equal(t, "USA", sh.Country)
	assert.Equal(t, []string{"Dobrodružný", "Rodinný", "Fantasy"}, sh.Genres)
	assert.Equal(t, []string{"Tim Burton"}, sh.Directors)
	assert.Equal(t, 72, sh.Rating)
	require.NotEmpty(t, sh.Pictures)
	assert.Contains(t, sh.Pictures[0], "/photos/", "a landscape still comes before the portrait poster")
	assert.Empty(t, sh.Seasons)
	assert.True(t, strings.HasPrefix(sh.Description, "Devatenáctiletou Alenku"), sh.Description)
	assert.Greater(t, len([]rune(sh.Description)), 300)
	assert.Contains(t, sh.Description, "(kterého namluvil Michael Sheen)", "no space before the bracket")
	assert.NotContains(t, sh.Description, "oficiální text distributora", "the source of the text is not part of it")
}

func TestParseTitleOfASeriesHasTheLength(t *testing.T) {
	sh, err := ParseTitle(fixture(t, "serial.html"), "https://www.csfd.cz/film/1479566-ctyrlistek/")
	require.NoError(t, err)
	assert.Equal(t, 117, sh.Runtime, "1 h 57 min is the length of all episodes, the minutage in the bracket is not used")
	assert.Equal(t, 9, sh.EpisodeMin, "\"Minutáž: 9 min\" is the usual length of an episode")
	assert.NotContains(t, sh.Description, "Česká televize", "the source of the text is not part of it")
	assert.Contains(t, sh.Description, "Hana Lamková napsala", "the name in the link joins the sentence")
}

func TestParseSeasonGivesNamesAndNumbers(t *testing.T) {
	eps, err := ParseSeason(fixture(t, "serie.html"))
	require.NoError(t, err)
	require.Len(t, eps, 7)
	assert.Equal(t, Episode{Season: 1, Number: 1, Name: "Kamarádi z Třeskoprsk", URL: "https://www.csfd.cz/film/1479566-ctyrlistek/1479568-kamaradi-z-treskoprsk/prehled/"}, eps[0])
	assert.Equal(t, "Šikovné rukavice", eps[2].Name)
	assert.Equal(t, "Kulový blesk", eps[6].Name)
	assert.Equal(t, 7, eps[6].Number)
}

func TestParseRefusesWhatIsNotAPageOfATitle(t *testing.T) {
	_, err := ParseTitle([]byte("<html><body>nothing</body></html>"), "https://www.csfd.cz/film/1-x/")
	assert.ErrorIs(t, err, ErrNoData, "a page that changed must not give an empty title")
	_, err = ParseSeason([]byte("<html></html>"))
	assert.ErrorIs(t, err, ErrNoData)
	_, _, err = ParsePageURL("https://www.csfd.cz/hledat/?q=pan")
	assert.ErrorIs(t, err, ErrNotPage)
	id, canonical, err := ParsePageURL("csfd.cz/film/1479566-ctyrlistek/1479570-sikovne-rukavice/prehled/")
	require.NoError(t, err)
	assert.Equal(t, 1479566, id)
	assert.Equal(t, "https://www.csfd.cz/film/1479566-ctyrlistek/", canonical)
}

func TestClientReadsOnlyFilmPages(t *testing.T) {
	c := NewClient()
	assert.False(t, allowed("https://www.csfd.cz/hledat/?q=pan"), "the search is forbidden by robots.txt")
	assert.False(t, allowed("https://www.csfd.cz/film/1-x/prehled/?pageRating=2"), "the forbidden query parts")
	assert.False(t, allowed("https://example.org/film/1-x/"), "another site")
	assert.True(t, allowed("https://www.csfd.cz/film/1479566-ctyrlistek/1479567-serie-1/prehled/"))
	_, err := c.Season(context.Background(), "https://www.csfd.cz/hledat/?q=pan") // refused before any request is made
	assert.ErrorIs(t, err, ErrNotPage)
	assert.Contains(t, c.UserAgent, "videosat", "the client says who it is")
}

func TestRelativeLinksOfASeasonListBecomeWholeAddresses(t *testing.T) {
	// the pages of some series link the seasons with "/film/…" only
	list := `<div class="film-episodes-list"><ul><li><h3 class="film-title-inline"><a href="/film/747545-pavouk-lukas/1667849-serie-1/prehled/" class="film-title-name">Série 1</a><span class="film-title-info"><span class="bullet"></span><span class="info">2017</span><span class="bullet"></span>32 epizod</span></h3></li></ul></div>`
	seasons := parseSeasons(reList.FindStringSubmatch(list)[1])
	require.Len(t, seasons, 1)
	assert.Equal(t, "https://www.csfd.cz/film/747545-pavouk-lukas/1667849-serie-1/prehled/", seasons[0].URL)
	assert.True(t, allowed(seasons[0].URL), "the client reads it")
	assert.Equal(t, 32, seasons[0].Episodes)
}

func TestParseTitleOfASeriesWithOneSeasonListsItsEpisodes(t *testing.T) {
	sh, err := ParseTitle(fixture(t, "serial_1rada.html"), "https://www.csfd.cz/film/177376-povidani-o-pejskovi-a-kocicce/")
	require.NoError(t, err)
	assert.True(t, sh.Series)
	assert.Equal(t, "Povídání o pejskovi a kočičce", sh.Name)
	assert.Empty(t, sh.Seasons, "no list of seasons: the episodes are on the page itself")
	require.Len(t, sh.Episodes, 6)
	assert.Equal(t, Episode{Season: 1, Number: 1, Name: "Jak pejsek s kočičkou myli podlahu", URL: "https://www.csfd.cz/film/177376-povidani-o-pejskovi-a-kocicce/116566-jak-pejsek-s-kocickou-myli-podlahu/prehled/"}, sh.Episodes[0])
	assert.Equal(t, "O panence, která tence plakala", sh.Episodes[4].Name)
	assert.Equal(t, 6, sh.Episodes[5].Number)
	assert.True(t, allowed(sh.Episodes[0].URL), "the relative link became a whole address the client may read")

	sr, err := ParseTitle(fixture(t, "serial.html"), "https://www.csfd.cz/film/1479566-ctyrlistek/")
	require.NoError(t, err)
	assert.Empty(t, sr.Episodes, "a series with seasons has them listed, not episodes")
}

func TestPicturesSkipThePlaceholdersOfTheSite(t *testing.T) {
	logo := `<meta property="og:image" content="https://static.pmgstatic.com/assets/images/c1a/logo-social.png">` +
		`"image":"//static.pmgstatic.com/assets/images/c1a/empty-image.svg"`
	assert.Empty(t, pictures(logo), "the logo and the empty image are not pictures of the title")

	poster := `<meta property="og:image" content="https://static.pmgstatic.com/assets/images/c1a/logo-social.png">` +
		`"image":"https:\/\/image.pmgstatic.com\/cache\/resized\/w420\/files\/images\/film\/posters\/000\/052\/52692_7605e5.jpg"`
	assert.Equal(t, []string{"https://image.pmgstatic.com/cache/resized/w936/files/images/film/posters/000/052/52692_7605e5.jpg"}, pictures(poster), "the poster in the larger width")

	still := `<meta property="og:image" content="https://image.pmgstatic.com/cache/resized/w936/files/images/film/photos/000/1/1_a.jpg">` + poster
	got := pictures(still)
	require.Len(t, got, 2)
	assert.Contains(t, got[0], "/photos/", "a still before the poster")
}

func TestParseSeasonsNumbersNamedSeasonsByTheirOrder(t *testing.T) {
	item := func(href, name, info string) string {
		return `<li>
<h3 class="film-title-inline"><a href="` + href + `" class="film-title-name">` + name + `</a><span class="film-title-info"><span class="bullet"></span><span class="info">2012</span><span class="bullet"></span>` + info + `</span></h3></li>`
	}
	named := parseSeasons(item("/film/1-x/2-zavodnici/prehled/", "Závodníci z ostrova Berk", "20 epizod") + item("/film/1-x/3-ochranci/prehled/", "Ochránci z ostrova Berk", "20 epizod"))
	require.Len(t, named, 2)
	assert.Equal(t, Season{Number: 1, URL: "https://www.csfd.cz/film/1-x/2-zavodnici/prehled/", Year: 2012, Episodes: 20}, named[0])
	assert.Equal(t, 2, named[1].Number)

	numbered := parseSeasons(item("/film/1-x/5-serie-2/prehled/", "Série 2", "13 epizod"))
	require.Len(t, numbered, 1)
	assert.Equal(t, 2, numbered[0].Number, "a numbered season keeps its number")

	assert.Empty(t, parseSeasons(item("/film/1-x/9-myli-podlahu/prehled/", "Jak myli podlahu (E01)", "")), "an episode is not a season")
}
