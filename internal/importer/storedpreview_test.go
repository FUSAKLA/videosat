package importer

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"videosat/internal/model"
)

func TestPreviewSetSeesThePreviewOfATitleAndOfAnEpisode(t *testing.T) {
	file, empty := "a.gif", ""
	title := model.Title{ID: 1, PreviewFile: &file, Seasons: []model.Season{{Episodes: []model.Episode{
		{ID: 10, PreviewFile: &file}, {ID: 11}, {ID: 12, PreviewFile: &empty}}}}}
	assert.True(t, previewSet(title, 0), "the title has one")
	assert.True(t, previewSet(title, 10), "the episode has one")
	assert.False(t, previewSet(title, 11), "the episode has none")
	assert.False(t, previewSet(title, 12), "an empty name is none")
	assert.False(t, previewSet(title, 99), "an unknown episode")
	assert.False(t, previewSet(model.Title{}, 0), "a title without a preview")
}
