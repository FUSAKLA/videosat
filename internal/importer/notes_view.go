package importer

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// NoteView is one finding of an import that needs a look, taken apart from the long text of the task so the queue page can show a short
// line and the episodes only when the owner opens it.
type NoteView struct {
	// Kind: progress (Count of Total expected episodes found), missing, above (numbered above what a database has), not_added (found, but the
	// season of the title has episodes of another length), no_season (found, but the title has not the season), other_length (recordings of
	// another length than an episode), unnumbered, kept (a reimport did not find them), other (Text says it).
	Kind  string   `json:"kind"`
	Count int      `json:"count,omitempty"`
	Total int      `json:"total,omitempty"`
	Codes []string `json:"codes,omitempty"` // the episodes, "1x05"
	Text  string   `json:"text,omitempty"`
	// Seasons are the seasons of a season_video or season_video_kept finding: seasons that the video of the whole season stands in for
	// (Found of Total episodes were found), and seasons that have it found but kept their own episodes.
	Seasons []SeasonNote `json:"seasons,omitempty"`
}

// SeasonNote is a season in a finding.
type SeasonNote struct {
	Season int `json:"season"`
	Found  int `json:"found,omitempty"`
	Total  int `json:"total,omitempty"`
}

var (
	reProgressNote = regexp.MustCompile(`^found (\d+) of (\d+) expected episodes`)
	reMoreInReport = regexp.MustCompile(`\(and (\d+) more`)
	reCheckPrefix  = regexp.MustCompile(`^(?:re)?imported, check: `)
	reSeasonVideo  = regexp.MustCompile(`^season (\d+): (\d+) of (\d+) episodes found, replaced by one video of the whole season`)
	reSeasonKept   = regexp.MustCompile(`^season ([\d, ]+): found the video of the whole season`)
)

// notesOrder is the order the findings are shown in.
var notesOrder = map[string]int{"progress": 0, "missing": 1, "season_video": 2, "season_video_kept": 3, "above": 4, "not_added": 5, "no_season": 6, "other_length": 7, "unnumbered": 8, "kept": 9, "other": 10}

// parseNotes takes the text of an import task that needs a look ("imported, check: a; b; c") apart into findings. Findings of one kind are
// put together (an import may note a hundred episodes numbered above the count of a database, one by one).
func parseNotes(detail string) []NoteView {
	detail = reCheckPrefix.ReplaceAllString(strings.TrimSpace(detail), "")
	if detail == "" {
		return nil
	}
	byKind := map[string]*NoteView{}
	add := func(kind string, codes []string, count int, text string) {
		n := byKind[kind]
		if n == nil {
			n = &NoteView{Kind: kind}
			byKind[kind] = n
		}
		for _, c := range codes {
			if !containsString(n.Codes, c) {
				n.Codes = append(n.Codes, c)
			}
		}
		n.Count += count
		if text != "" && !strings.Contains(n.Text, text) {
			if n.Text != "" {
				n.Text += "; "
			}
			n.Text += text
		}
	}
	for _, frag := range strings.Split(detail, "; ") {
		frag = strings.TrimSpace(frag)
		if frag == "" {
			continue
		}
		codes := codesIn(frag)
		switch {
		case reProgressNote.MatchString(frag):
			m := reProgressNote.FindStringSubmatch(frag)
			n := byKind["progress"]
			if n == nil {
				n = &NoteView{Kind: "progress"}
				byKind["progress"] = n
			}
			n.Count, _ = strconv.Atoi(m[1])
			n.Total, _ = strconv.Atoi(m[2])
		case reSeasonVideo.MatchString(frag):
			m := reSeasonVideo.FindStringSubmatch(frag)
			n := byKind["season_video"]
			if n == nil {
				n = &NoteView{Kind: "season_video"}
				byKind["season_video"] = n
			}
			se, _ := strconv.Atoi(m[1])
			f, _ := strconv.Atoi(m[2])
			tot, _ := strconv.Atoi(m[3])
			n.Seasons = append(n.Seasons, SeasonNote{Season: se, Found: f, Total: tot})
			n.Count = len(n.Seasons)
		case reSeasonKept.MatchString(frag):
			n := byKind["season_video_kept"]
			if n == nil {
				n = &NoteView{Kind: "season_video_kept"}
				byKind["season_video_kept"] = n
			}
			for _, p := range strings.Split(reSeasonKept.FindStringSubmatch(frag)[1], ",") {
				if se, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
					n.Seasons = append(n.Seasons, SeasonNote{Season: se})
				}
			}
			n.Count = len(n.Seasons)
		case strings.HasPrefix(frag, "chybí díly: "):
			add("missing", codes, 0, "")
		case strings.HasPrefix(frag, "episode ") && strings.Contains(frag, " is numbered above"):
			add("above", codes[:min(1, len(codes))], 0, "")
		case strings.Contains(frag, "not added:") && strings.Contains(frag, "does not have their season"):
			add("no_season", codes, 0, "")
		case strings.Contains(frag, "not added:"):
			add("not_added", codes, 0, "")
		case strings.Contains(frag, "recordings of another length than an episode"):
			n := len(reURL.FindAllString(frag, -1))
			if m := reMoreInReport.FindStringSubmatch(frag); m != nil {
				more, _ := strconv.Atoi(m[1])
				n += more
			}
			add("other_length", nil, n, "")
		case strings.Contains(frag, "díly nemají čísla v názvech"):
			add("unnumbered", nil, 0, "")
		case strings.Contains(frag, "kept as they were:"):
			add("kept", codes, 0, "")
		default:
			add("other", nil, 0, frag)
		}
	}
	out := make([]NoteView, 0, len(byKind))
	for _, n := range byKind {
		if len(n.Codes) > 0 {
			sortCodes(n.Codes)
			n.Count = len(n.Codes)
		}
		out = append(out, *n)
	}
	sort.Slice(out, func(i, j int) bool { return notesOrder[out[i].Kind] < notesOrder[out[j].Kind] })
	return out
}

// codesIn lists the episode codes of a text, in the form the notes use ("1x05"), without repeats.
func codesIn(text string) []string {
	var out []string
	for _, m := range reCode.FindAllStringSubmatch(text, -1) {
		se, _ := strconv.Atoi(m[1])
		ep, _ := strconv.Atoi(m[2])
		if c := code(se, ep); !containsString(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func sortCodes(codes []string) {
	key := func(c string) (int, int) {
		m := reCode.FindStringSubmatch(c)
		if m == nil {
			return 0, 0
		}
		se, _ := strconv.Atoi(m[1])
		ep, _ := strconv.Atoi(m[2])
		return se, ep
	}
	sort.Slice(codes, func(i, j int) bool {
		si, ei := key(codes[i])
		sj, ej := key(codes[j])
		return si < sj || si == sj && ei < ej
	})
}

// worthTaking says whether the findings are more than a text that is the same as the detail (then there is nothing to put in order).
func worthTaking(notes []NoteView) bool {
	for _, n := range notes {
		if n.Kind != "other" {
			return true
		}
	}
	return len(notes) > 1
}
