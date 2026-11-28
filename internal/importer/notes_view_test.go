package importer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotesAreTakenApartAndPutTogether(t *testing.T) {
	// texts the importer really left in the queue
	got := parseNotes("imported, check: chybí díly: 1x06, 1x14, 2x01; found 12 of 15 expected episodes (missing 1x06, 1x14, 2x01); " +
		"episode 1x08 is numbered above the 7 episodes TMDB has in the season; episode 1x09 is numbered above the 7 episodes TMDB has in the season; " +
		"found, but their season in the catalog has episodes of another length (compilations, put together by hand?), not added: 1x02, 1x05; " +
		"recordings of another length than an episode (compilations?), not used: https://prehraj.to/a/1 https://prehraj.to/b/2 (and 3 more in the report); " +
		"the chosen recording has no dubbing mark in its name, check the language")
	kinds := map[string]NoteView{}
	var order []string
	for _, n := range got {
		kinds[n.Kind] = n
		order = append(order, n.Kind)
	}
	assert.Equal(t, []string{"progress", "missing", "above", "not_added", "other_length", "other"}, order, "in the order they are shown")
	assert.Equal(t, 12, kinds["progress"].Count)
	assert.Equal(t, 15, kinds["progress"].Total)
	assert.Equal(t, []string{"1x06", "1x14", "2x01"}, kinds["missing"].Codes)
	assert.Equal(t, 3, kinds["missing"].Count)
	assert.Equal(t, []string{"1x08", "1x09"}, kinds["above"].Codes, "one finding for all the episodes numbered above")
	assert.Equal(t, []string{"1x02", "1x05"}, kinds["not_added"].Codes)
	assert.Equal(t, 5, kinds["other_length"].Count, "the listed recordings and those only in the report")
	assert.Contains(t, kinds["other"].Text, "no dubbing mark")

	assert.Equal(t, "no_season", parseNotes("found, but the catalog does not have their season, not added: 3x01, 3x02")[0].Kind)
	assert.Equal(t, "kept", parseNotes("reimported, check: the new search did not find them, kept as they were: 1x27, 1x28")[0].Kind)
	assert.Equal(t, "unnumbered", parseNotes("díly nemají čísla v názvech, pořadí je podle abecedy; zkontroluj, že nechybí nebo nepřebývá díl")[0].Kind)
	assert.Empty(t, parseNotes(""))
	assert.False(t, worthTaking(parseNotes("HTTP 503 from the site")), "an error text is shown as it is")
	assert.True(t, worthTaking(parseNotes("chybí díly: 1x01")))
}

func TestTaskViewsOfImportsCarryTheirFindings(t *testing.T) {
	s := taskService(t, &fakeSink{})
	s.runImport = func(_ context.Context, _ Wanted, _ bool) (Outcome, bool) {
		return Outcome{Status: statusDone, Notes: []string{"chybí díly: 1x08, 1x09", "found 7 of 9 expected episodes (missing 1x08–1x09)"}}, true
	}
	_, _, err := s.EnqueueImport(film("Dil"))
	require.NoError(t, err)
	runTasks(t, s)
	views := s.Tasks()
	require.Len(t, views, 1)
	require.Len(t, views[0].Notes, 2)
	assert.Equal(t, "progress", views[0].Notes[0].Kind)
	assert.Equal(t, "missing", views[0].Notes[1].Kind)
	assert.Contains(t, views[0].Detail, "chybí díly: 1x08, 1x09", "the full text stays: the owner's decision is read from it")
}
