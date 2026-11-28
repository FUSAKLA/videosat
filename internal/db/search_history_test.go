package db

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openMem(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSearchHistoryDedupesRaisesAndSkipsEmpty(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	for _, q := range []string{"Pavouk", "  ", "Ovečka   Shaun", "pavouk"} {
		require.NoError(t, s.RecordSearch(ctx, q))
	}
	got, err := s.RecentSearches(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"pavouk", "Ovečka Shaun"}, got, "the same query regardless of letter case is only promoted, an empty one is skipped")
	assert.Len(t, mustRecent(t, s, 1), 1, "limit")
}

func TestSearchHistoryKeepsOnlyNewestFifty(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	for i := 0; i < maxSearchHistory+10; i++ {
		require.NoError(t, s.RecordSearch(ctx, fmt.Sprintf("dotaz %02d", i)))
	}
	got := mustRecent(t, s, 100)
	require.Len(t, got, maxSearchHistory)
	assert.Equal(t, "dotaz 59", got[0])
	assert.Equal(t, "dotaz 10", got[len(got)-1], "the oldest ten were dropped")
}

func mustRecent(t *testing.T, s *Store, n int) []string {
	t.Helper()
	got, err := s.RecentSearches(context.Background(), n)
	require.NoError(t, err)
	return got
}

func TestSearchHistoryCanBeDeletedPerItemAndAll(t *testing.T) {
	s, ctx := openMem(t), context.Background()
	for _, q := range []string{"Krteček", "pohádky", "Mach a Šebestová"} {
		require.NoError(t, s.RecordSearch(ctx, q))
	}
	require.NoError(t, s.DeleteSearch(ctx, "  KRTECEK "), "case, diacritics and spaces do not matter")
	got, err := s.RecentSearches(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"Mach a Šebestová", "pohádky"}, got)
	require.NoError(t, s.ClearSearches(ctx))
	got, err = s.RecentSearches(ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, got)
}
