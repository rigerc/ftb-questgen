// Package verify is the disk-vs-live reconciliation (M8 of PLAN.md §7,
// §6.10): compare what the game thinks the book is (`GET /quests` over the
// quest bridge's HTTP API) with the files on disk, joined on the chapter
// `filename`. Readiness is not correctness — the bridge can report
// questsSynchronized while FTB Quests has silently dropped or re-id'd half
// the chapters a merge just touched (AGENTS.md #7).
//
// It is reference behavior of skill/scripts/verify_load.py (the parity
// oracle): the same per-chapter statuses (missing / re-id'd / blank title
// / group fallback / quest count / extra), the same title- and id-based
// fallback matching, the same exit-code contract (0 clean, 1 anomalies,
// 2 unreachable) — computed from the parsed document model on the disk
// side instead of the oracle's regexes.
//
// Verify cannot see typo'd item ids (PLAN §6.10: FTB substitutes barrier
// blocks and the load stays happy) — that is the manifest-backed item
// check's job, not verify's.
//
// Tests are OFFLINE: the reconciliation runs against recorded `GET
// /quests` payloads (testdata/verify/payloads); the HTTP fetch layer is
// exercised against a local listener only (127.0.0.1, the PLAN §4 rule).
package verify

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/snbt"
)

// DefaultGroup is the group id FTB loads a chapter with when its `group:`
// is missing or already the default — the group-fallback signal.
const DefaultGroup = "0000000000000000"

// Statuses, exactly the Python oracle's strings.
const (
	StatusOK            = "ok"
	StatusReID          = "re-id'd"
	StatusBlankTitle    = "blank title"
	StatusGroupFallback = "group fallback"
	StatusQuestCount    = "quest count"
	StatusMissing       = "missing"
	StatusExtra         = "extra"
)

// DiskChapter is one on-disk chapter's loaded state.
type DiskChapter struct {
	File   string `json:"file"`
	ID     string `json:"id"`
	Title  string `json:"title"`
	Group  string `json:"group"`
	Quests int    `json:"quests"`
}

// LiveChapter is one chapter as the loaded book reports it.
type LiveChapter struct {
	Filename string `json:"filename"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Group    string `json:"group"`
	Quests   int    `json:"quests"`
}

// Row is one reconciliation line, per chapter (plus one per extra).
type Row struct {
	Chapter string `json:"chapter"`
	Status  string `json:"status"`
	DiskID  string `json:"disk_id,omitempty"`
	LiveID  string `json:"live_id,omitempty"`
	Title   string `json:"title,omitempty"`
	Group   string `json:"group,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// Report is the reconciliation result; its JSON form is the --json output.
type Report struct {
	Health   map[string]any `json:"health,omitempty"`
	Chapters []Row          `json:"chapters"`
	Extra    []Row          `json:"extra"`
	OK       bool           `json:"ok"`
}

// DiskChapters builds the disk side from a loaded book. Titles come from
// the book's own style: lang-style books read `chapter.<id>.title` (the
// en_us file preferred, as the oracle reads lang/en_us.snbt), inline-style
// books read the inline title. Quest counts are distinct quest ids — the
// oracle's `len(set(QUEST_ID.findall(text)))`.
func DiskChapters(b *book.Book) []DiskChapter {
	// The oracle reads lang/en_us.snbt only; en_us is preferred here too,
	// with the first lang file as the fallback for books that ship another
	// locale only.
	lang := map[string]string{}
	var src *book.LangFile
	for i := range b.Lang {
		if b.Lang[i].Locale == "en_us" {
			src = &b.Lang[i]
			break
		}
	}
	if src == nil && len(b.Lang) > 0 {
		src = &b.Lang[0]
	}
	if src != nil {
		for _, e := range src.Entries() {
			lang[e.Key] = e.Text
		}
	}
	langStyle := b.Style() == book.StyleLang

	var out []DiskChapter
	for _, c := range b.Chapters {
		dc := DiskChapter{
			File:  chapterFilename(c),
			ID:    c.ID(),
			Group: c.Group(),
		}
		if dc.Group == "" {
			dc.Group = DefaultGroup
		}
		if dc.ID != "" {
			if t, ok := lang["chapter."+dc.ID+".title"]; ok && langStyle {
				dc.Title = stripCodes(t)
			}
		}
		if dc.Title == "" && !langStyle {
			dc.Title = stripCodes(c.Title())
		}
		dc.Quests = distinctQuestIDs(c)
		out = append(out, dc)
	}
	return out
}

// stripCodes is the oracle's `&[0-9a-z]` strip.
var stripCodesRe = regexp.MustCompile(`&[0-9a-z]`)

func stripCodes(s string) string {
	return strings.TrimSpace(stripCodesRe.ReplaceAllString(s, ""))
}

func distinctQuestIDs(c book.Chapter) int {
	seen := map[string]bool{}
	n := 0
	for _, q := range c.Quests() {
		if id := q.ID(); id != "" && !seen[id] {
			seen[id] = true
			n++
		}
	}
	return n
}

// chapterFilename is the join key: the chapter's `filename` field (the
// stem the game keys on), falling back to the file's stem when the field
// is missing — exactly the oracle's `fm.group(1) if fm else path.stem`.
func chapterFilename(c book.Chapter) string {
	if v, ok := c.Doc().Get("filename"); ok {
		if s, ok := v.(*snbt.Scalar); ok {
			if name := s.Text(); name != "" {
				return name
			}
		}
	}
	return strings.TrimSuffix(c.Filename, ".snbt")
}

// ParsePayload parses a recorded or live `GET /quests` body into chapters,
// keyed by filename, in the same shape the oracle's live_chapters builds.
// The payload's chapter ids name the group each chapter loaded into.
func ParsePayload(data []byte) (map[string]LiveChapter, error) {
	var payload struct {
		ChapterGroups []struct {
			ID       string `json:"id"`
			Chapters []struct {
				Filename        string          `json:"filename"`
				ChapterFilename string          `json:"chapterFilename"`
				ID              string          `json:"id"`
				Title           string          `json:"title"`
				Quests          json.RawMessage `json:"quests"`
			} `json:"chapters"`
		} `json:"chapterGroups"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("verify: %w", err)
	}
	out := map[string]LiveChapter{}
	for _, g := range payload.ChapterGroups {
		for _, ch := range g.Chapters {
			name := ch.Filename
			if name == "" {
				name = ch.ChapterFilename
			}
			if name == "" {
				name = ch.ID
			}
			qn := 0
			if len(ch.Quests) > 0 {
				var arr []json.RawMessage
				if err := json.Unmarshal(ch.Quests, &arr); err == nil {
					qn = len(arr)
				}
			}
			out[name] = LiveChapter{
				Filename: name,
				ID:       ch.ID,
				Title:    stripCodes(ch.Title),
				Group:    g.ID,
				Quests:   qn,
			}
		}
	}
	return out, nil
}

// Reconcile joins disk and live on filename with the oracle's fallback
// matching: a disk chapter whose filename is absent is matched by title
// (re-id'd under a new name — well, renamed) or by id (the file was
// renamed under the same id), before it is called missing. Chapters the
// loaded book carries that are not on disk are extras — a stale book in
// memory.
func Reconcile(disk []DiskChapter, live map[string]LiveChapter) *Report {
	r := &Report{Chapters: []Row{}, Extra: []Row{}}
	byID := map[string]string{}    // live id -> live filename
	byTitle := map[string]string{} // live title -> live filename
	for name, lv := range live {
		if lv.ID != "" {
			byID[lv.ID] = name
		}
		if lv.Title != "" {
			byTitle[lv.Title] = name
		}
	}

	for _, d := range disk {
		row := Row{Chapter: d.File, DiskID: d.ID, Title: d.Title}
		if lv, ok := live[d.File]; ok {
			row.LiveID = lv.ID
			row.Group = lv.Group
			row.Status = matchStatus(d, lv)
			if row.Status == StatusQuestCount {
				row.Detail = fmt.Sprintf("quests: disk %d, live %d", d.Quests, lv.Quests)
			}
		} else if name, ok := byTitle[d.Title]; ok && d.Title != "" {
			lv := live[name]
			row.LiveID = lv.ID
			row.Group = lv.Group
			row.Status = StatusReID
			row.Detail = fmt.Sprintf("loaded under %q", name)
		} else if name, ok := byID[d.ID]; ok && d.ID != "" {
			row.LiveID = live[name].ID
			row.Group = live[name].Group
			row.Status = StatusOK
			row.Detail = fmt.Sprintf("loaded under %q", name)
		} else {
			row.Status = StatusMissing
			row.Detail = "on disk, absent from the loaded book"
		}
		r.Chapters = append(r.Chapters, row)
	}

	for name, lv := range live {
		found := false
		for _, d := range disk {
			if d.File == name {
				found = true
				break
			}
		}
		if !found {
			r.Extra = append(r.Extra, Row{
				Chapter: name, Status: StatusExtra,
				LiveID: lv.ID, Title: lv.Title, Group: lv.Group,
				Detail: "loaded, not on disk (stale book in memory?)",
			})
		}
	}
	sort.Slice(r.Extra, func(i, j int) bool { return r.Extra[i].Chapter < r.Extra[j].Chapter })

	r.OK = true
	for _, row := range r.Chapters {
		if row.Status != StatusOK {
			r.OK = false
		}
	}
	if len(r.Extra) > 0 {
		r.OK = false
	}
	return r
}

// matchStatus mirrors the oracle's four checks in order: id, title,
// group fallback, quest count.
func matchStatus(d DiskChapter, lv LiveChapter) string {
	switch {
	case lv.ID != d.ID:
		return StatusReID
	case lv.Title == "":
		return StatusBlankTitle
	case lv.Group == DefaultGroup && d.Group != DefaultGroup:
		return StatusGroupFallback
	case lv.Quests > 0 && d.Quests > 0 && lv.Quests != d.Quests:
		return StatusQuestCount
	}
	return StatusOK
}
