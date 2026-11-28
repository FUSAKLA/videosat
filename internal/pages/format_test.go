package pages

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func ptr[T any](v T) *T { return &v }

func TestPlural(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{{1, "1 řada"}, {2, "2 řady"}, {4, "4 řady"}, {5, "5 řad"}, {11, "11 řad"}, {0, "0 řad"}}
	for _, tt := range tests {
		assert.Equal(t, tt.want, seasonsLabel(tt.n))
	}
	assert.Equal(t, "1 epizoda", episodesLabel(1))
	assert.Equal(t, "3 epizody", episodesLabel(3))
	assert.Equal(t, "26 epizod", episodesLabel(26))
}

func TestPartsLabel(t *testing.T) {
	assert.Equal(t, "1 díl", partsLabel(1))
	assert.Equal(t, "3 díly", partsLabel(3))
	assert.Equal(t, "14 dílů", partsLabel(14))
}

func TestItemsLabel(t *testing.T) {
	assert.Equal(t, "1 položka", itemsLabel(1))
	assert.Equal(t, "3 položky", itemsLabel(3))
	assert.Equal(t, "14 položek", itemsLabel(14))
	assert.Equal(t, "0 položek", itemsLabel(0))
}

func TestCsfdBadgeThresholds(t *testing.T) {
	tests := []struct {
		percent int
		class   string
	}{{100, "good"}, {70, "good"}, {69, "mid"}, {40, "mid"}, {39, "low"}, {0, "low"}}
	for _, tt := range tests {
		assert.Equal(t, tt.class, csfdBadge(ptr(tt.percent)).Class, tt.percent)
	}
	assert.Nil(t, csfdBadge(nil))
	assert.Equal(t, "ČSFD 78 %", csfdBadge(ptr(78)).Text)
	assert.Equal(t, "78 %", csfdBadge(ptr(78)).Short)
}

func TestLangChip(t *testing.T) {
	assert.Equal(t, "CZ", langChip(ptr("cs"), false))
	assert.Equal(t, "CZ", langChip(ptr("cs"), true), "dubbing is not said, the language is enough")
	assert.Equal(t, "SK", langChip(ptr("sk"), true))
	assert.Equal(t, "EN", langChip(ptr("en"), false))
	assert.Equal(t, "", langChip(nil, true))
}

func TestLangNames(t *testing.T) {
	assert.Equal(t, "Čeština", langName("cs"))
	assert.Equal(t, "FR", langName("fr"))
	assert.Equal(t, "čeština", langAdj("cs"))
}

func TestColorClassIsStable(t *testing.T) {
	assert.Equal(t, colorClass("Auta"), colorClass("Auta"))
	assert.Regexp(t, `^hue([0-9]|1[01])$`, colorClass("Zvířátka"))
}

func TestJoinPartsSkipsEmpty(t *testing.T) {
	assert.Equal(t, "84 min · CZ", joinParts("84 min", "", "CZ", ""))
}
