package importer

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"videosat/internal/importer/prehraj"
	"videosat/internal/videodl"
)

// probeTimeout bounds one reading of a recording: ffprobe fetches only the headers of the file through HTTP ranges.
const probeTimeout = 30 * time.Second

// langCode turns the language tag of an audio stream ("cze", "slo", "eng", "cs") into a two-letter code; "" for an unknown or
// undefined one ("und", "mis", "zxx", an empty tag).
func langCode(tag string) string {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "cze", "ces", "cs", "cz":
		return "cs"
	case "slo", "slk", "sk":
		return "sk"
	case "eng", "en":
		return "en"
	case "ger", "deu", "de":
		return "de"
	case "pol", "pl":
		return "pl"
	case "rus", "ru":
		return "ru"
	case "fre", "fra", "fr":
		return "fr"
	case "jpn", "ja":
		return "ja"
	}
	return ""
}

// parseAudioLangs reads the output of ffprobe (one language tag per line) as the distinct two-letter codes, in the order of the streams.
func parseAudioLangs(out string) []string {
	var langs []string
	for _, line := range strings.Split(out, "\n") {
		if c := langCode(line); c != "" && !slices.Contains(langs, c) {
			langs = append(langs, c)
		}
	}
	return langs
}

// probeAudioLangs asks ffprobe for the language tags of the audio streams of a file (an https address). nil when ffprobe is not
// installed, the file cannot be read or its streams carry no (known) language: then nothing is known, which is not "not Czech".
func probeAudioLangs(ctx context.Context, src string) []string {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "a",
		"-show_entries", "stream_tags=language", "-of", "default=nw=1:nk=1", src).Output()
	if err != nil {
		return nil
	}
	return parseAudioLangs(string(out))
}

// audioLangs gives the languages of the audio tracks of a recording on prehraj.to: the page is read through the client of the site (so
// the limit of the requests holds and the page is cached), the address of the video is taken from it and ffprobe reads its tags.
// nil means unknown.
func (p *Pipeline) audioLangs(page string) []string {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return nil
	}
	var body []byte
	var err error
	p.withPrehraj(false, func(c *prehraj.Client) { body, err = c.Get(page) })
	if err != nil {
		return nil
	}
	src, err := videodl.ExtractSource(string(body))
	if err != nil {
		return nil
	}
	return probeAudioLangs(p.ctx, src)
}

// audioNote checks the one recording that was finally chosen: when the title should be Czech and the audio tracks of the file are tagged
// with other languages only, it says so (for the review). Nothing is known without a tag or without ffprobe, and then there is no note.
// The choice itself is never changed by it: the candidates are not probed, only the chosen one.
func (p *Pipeline) audioNote(w prehraj.Want, r prehraj.Result) string {
	if w.Lang != "" && w.Lang != "cs" {
		return ""
	}
	read := p.audioLangs
	if p.langs != nil {
		read = p.langs
	}
	langs := read(r.URL)
	if len(langs) == 0 || slices.Contains(langs, "cs") {
		return ""
	}
	return fmt.Sprintf("the audio of the chosen recording is tagged %s (no Czech), check the language", strings.Join(langs, ", "))
}
