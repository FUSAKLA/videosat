// Package titles holds the catalog title structures shared by all sources, their sanitization before the upload and the pusher
// that sends them to the katalog API.
package titles

// The structures match the body of POST /api/v1/titles (see DESIGN.md).
type Episode struct {
	Number      int    `json:"number,omitempty"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	RuntimeMin  *int   `json:"runtime_min,omitempty"`
	PosterFile  string `json:"poster_file,omitempty"`  // episode image (a media file on the server)
	PreviewFile string `json:"preview_file,omitempty"` // animated preview (GIF media file on the server)
}

type Season struct {
	Number   int       `json:"number"`
	Episodes []Episode `json:"episodes"`
}

// Meta is removed when sending; it serves for checking and for the side file with the posters.
type Meta struct {
	Confidence string   `json:"confidence"` // high | low | single
	FilmIDs    []int    `json:"film_ids"`
	PosterID   int      `json:"poster_id,omitempty"`
	Review     []string `json:"review,omitempty"`
}

type Title struct {
	Type         string   `json:"type"`
	Name         string   `json:"name"`
	OriginalName string   `json:"original_name,omitempty"`
	Description  string   `json:"description,omitempty"`
	Year         *int     `json:"year,omitempty"`
	AgeMin       *int     `json:"age_min,omitempty"`
	AudioLang    string   `json:"audio_lang,omitempty"`
	IsDubbed     bool     `json:"is_dubbed,omitempty"`
	URL          string   `json:"url,omitempty"`
	RuntimeMin   *int     `json:"runtime_min,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Collection   string   `json:"collection,omitempty"`
	Director     string   `json:"director,omitempty"`
	CsfdURL      string   `json:"csfd_url,omitempty"`
	CsfdPercent  *int     `json:"csfd_percent,omitempty"`
	PosterFile   string   `json:"poster_file,omitempty"`
	PreviewFile  string   `json:"preview_file,omitempty"`
	Seasons      []Season `json:"seasons,omitempty"`
	Meta         *Meta    `json:"_meta,omitempty"`
}
