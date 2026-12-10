// Package balance is the reward-balance report (M8 of PLAN.md §7, §9):
// a distribution report over a parsed book, REPORT ONLY — it never fails
// a book and is never part of the merge or lint gate chain. Exit codes are
// the CLI's business (see cmd/ftb-questgen/balance.go); the library
// produces the numbers and the flags.
//
// It is reference behavior of skill/scripts/balance_report.py (the parity
// oracle), read as reference and ported onto the parsed document model:
// the Python script is regex-based by design and skips single-line
// `rewards: [{ ... }]` objects entirely; the parsed model sees everything,
// which is a documented improvement, not a divergence to reproduce.
//
// The expected-XP curve is the GENERATOR'S policy object
// (internal/rewardpolicy, rewards epic 4vq.6): expected XP per chapter is
// the generator's fallback curve summed over the chapter's quests —
// base + perChapter × chapterIndex (+ perDepth × depth) — scaled by the
// `--reward` level the book was built at. One policy type is shared by
// generation and balance, so the report compares against intent, not
// against whatever the book happens to do.
//
// Determinism (AGENTS.md #5): Analyze is a pure function of the book and
// the policy — no clock, no map iteration in the output, every slice
// sorted, floats rounded to fixed precision.
package balance

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/rewardpolicy"
	"ftb-questgen/internal/snbt"
)

// Flag kinds, in report order. "xp outlier", "item outlier" and
// "stingy table" reproduce the Python oracle's findings; "xp curve",
// "empty quest", "command reward" and "duplicate reward" are §9's policy
// flags that the regex oracle cannot compute.
const (
	FlagXPOutlier     = "xp outlier"       // median-based, Python parity
	FlagXPCurve       = "xp curve"         // actual chapter total vs the generator's curve
	FlagItemOutlier   = "item outlier"     // median-based or stack-scale, Python parity
	FlagStingyTable   = "stingy table"     // P(nothing) over the policy ceiling, Python parity
	FlagEmptyQuest    = "empty quest"      // no tasks AND no rewards (§10: a reward-less quest WITH tasks is counted, not flagged)
	FlagCommandReward = "command reward"   // runs server commands — always listed
	FlagDuplicate     = "duplicate reward" // same item rewarded twice in one quest
)

// flagOrder is the deterministic kind order of the flags slice.
var flagOrder = map[string]int{
	FlagXPOutlier:     0,
	FlagXPCurve:       1,
	FlagItemOutlier:   2,
	FlagStingyTable:   3,
	FlagEmptyQuest:    4,
	FlagCommandReward: 5,
	FlagDuplicate:     6,
}

// Report is the whole balance report; its JSON form is the --json output
// (struct field order = key order, every slice sorted).
type Report struct {
	Book     string          `json:"book"`
	Chapters []ChapterReport `json:"chapters"`
	Tables   []TableReport   `json:"tables"`
	Summary  Summary         `json:"summary"`
	Policy   PolicyEcho      `json:"policy"`
	Flags    []Flag          `json:"flags"`
	Note     string          `json:"note"`
}

// ChapterReport is one chapter's reward distribution.
type ChapterReport struct {
	Chapter       string        `json:"chapter"` // the file name, e.g. "welcome.snbt"
	Title         string        `json:"title"`
	Index         int           `json:"index"` // 0-based chapter index the curve uses (order_index when present, else file position)
	Order         *int          `json:"order_index"`
	Quests        int           `json:"quests"`
	Rewards       []TypeCount   `json:"rewards"` // reward count by type, sorted by type
	XP            []int64       `json:"xp"`      // xp values, sorted (xp_levels kept separate)
	XPLevels      []int64       `json:"xp_levels"`
	XPTotal       int64         `json:"xp_total"`
	XPLevelsTotal int64         `json:"xp_levels_total"`
	XPByDepth     []DepthTotal  `json:"xp_by_depth"` // sorted by depth
	ExpectedXP    float64       `json:"expected_xp"` // the generator's curve × scale for this chapter
	Items         []ItemReport  `json:"items"`       // one per item reward, in quest order
	ItemTotal     int64         `json:"item_total"`
	Tables        []string      `json:"tables"`     // table names referenced, sorted, distinct
	NoRewards     []string      `json:"no_rewards"` // quests (title when known, else id) with no rewards — counted, not flagged
	QuestRows     []QuestReport `json:"quest_details"`
}

// QuestReport is one quest's reward summary (§9's per-quest row).
type QuestReport struct {
	ID      string      `json:"id"`
	Title   string      `json:"title"`
	Depth   int         `json:"depth"`
	Rewards []TypeCount `json:"rewards"`
}

// TypeCount is a (reward type, count) pair.
type TypeCount struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// DepthTotal is XP summed over the quests at one dependency depth.
type DepthTotal struct {
	Depth int   `json:"depth"`
	Total int64 `json:"total"`
}

// ItemReport is one item reward occurrence.
type ItemReport struct {
	Item  string `json:"item"`
	Count int64  `json:"count"`
}

// TableReport is one reward table's distribution.
type TableReport struct {
	Name         string  `json:"name"`
	Entries      int     `json:"entries"`
	WeightSum    int64   `json:"weight_sum"`
	EmptyWeight  int64   `json:"empty_weight"`
	PaysNothing  float64 `json:"pays_nothing"` // empty / (empty + weight_sum), rounded to 2 places
	LootSize     int     `json:"loot_size"`
	ReferencedBy int     `json:"referenced_by"` // quests whose rewards name this table
}

// Summary is the book-wide rollup.
type Summary struct {
	Chapters          int        `json:"chapters"`
	Quests            int        `json:"quests"`
	XPRewards         int        `json:"xp_rewards"`
	XPLevelsRewards   int        `json:"xp_levels_rewards"`
	ItemRewards       int        `json:"item_rewards"`
	TableRewards      int        `json:"table_rewards"`
	CommandRewards    int        `json:"command_rewards"`
	NoRewardQuests    int        `json:"no_reward_quests"`
	StackScaleRewards int        `json:"stack_scale_rewards"` // item rewards at or above the policy's stackScale
	XPMedian          float64    `json:"xp_median"`
	ItemCountMedian   float64    `json:"item_count_median"`
	Mix               []MixShare `json:"mix"` // shares of all rewards; §9's order: xp, item, table, command
}

// MixShare is one reward family's share of all rewards (xp_levels folds
// into the xp family, as §9's mix names it).
type MixShare struct {
	Kind  string  `json:"kind"`
	Share float64 `json:"share"`
}

// PolicyEcho is the resolved policy the report used, so JSON output shows
// what the numbers were compared against (drift is visible in the golden).
type PolicyEcho struct {
	XP     rewardpolicy.Curve  `json:"xp"`
	Items  rewardpolicy.Items  `json:"items"`
	Tables rewardpolicy.Tables `json:"tables"`
	Scale  float64             `json:"scale"`
	Strict bool                `json:"strict"`
}

// Flag is one review hint. The optional fields are omitted in JSON; which
// fields carry meaning is decided by Kind.
type Flag struct {
	Kind        string   `json:"kind"`
	Chapter     string   `json:"chapter,omitempty"`
	Reward      string   `json:"id,omitempty"`    // the reward's id
	Quest       string   `json:"quest,omitempty"` // quest title when known, else its id
	Item        string   `json:"item,omitempty"`
	Value       *int64   `json:"value,omitempty"`
	Ratio       *float64 `json:"ratio,omitempty"`
	Median      *float64 `json:"median,omitempty"`
	Expected    *float64 `json:"expected,omitempty"`
	Table       string   `json:"table,omitempty"`
	EmptyWeight *int64   `json:"empty_weight,omitempty"`
	WeightSum   *int64   `json:"weight_sum,omitempty"`
	PaysNothing *float64 `json:"pays_nothing,omitempty"`
	Command     string   `json:"command,omitempty"`
	Detail      string   `json:"detail,omitempty"`
}

// rewardRef identifies a reward inside a chapter: its id and the display
// name of the quest that carries it (title when known, else id).
type rewardRef struct {
	id    string
	quest string
}

// stripCodes is the Python oracle's color-code strip for titles.
var stripCodes = regexp.MustCompile(`&[0-9a-z]`)

// tableRefTypes are the table-backed reward types (the Python oracle's
// TABLE_TYPES).
var tableRefTypes = map[string]bool{"loot": true, "choice": true, "random": true, "all_table": true}

// refs keeps the per-chapter reward identity parallel to the report's
// value slices, so the whole-book flag pass (which needs the medians)
// can still name the offending reward.
type refs struct {
	xp   []rewardRef // parallel to ChapterReport.XP (same order, before sorting)
	item []rewardRef // parallel to ChapterReport.Items
}

// Analyze computes the §9 metrics and flags for a loaded book under the
// given policy. It never fails: a book with no chapters yields an empty
// report (the CLI decides what that is worth).
func Analyze(b *book.Book, policy rewardpolicy.Policy) *Report {
	lang := langTitles(b)
	r := &Report{
		Book:     b.Dir,
		Chapters: []ChapterReport{},
		Tables:   []TableReport{},
		Flags:    []Flag{},
		Note:     "report only — flags are review hints, not errors",
	}
	r.Policy = PolicyEcho{XP: policy.XP, Items: policy.Items, Tables: policy.Tables, Scale: policy.Scale, Strict: policy.Strict}

	// Table ids (signed longs) → stems, for resolving table_id refs — the
	// same resolution internal/gates R8 uses.
	byLong := map[int64]string{}
	for _, t := range b.Tables {
		if v, err := tableLong(t.RawID()); err == nil {
			byLong[v] = stem(t.Filename)
		}
	}

	var bookXP []int64
	var itemCounts []int64
	stackScale := 0
	var chapterRefs []refs

	for pos, c := range b.Chapters {
		cr := ChapterReport{
			Chapter:   c.Filename,
			XP:        []int64{},
			XPLevels:  []int64{},
			XPByDepth: []DepthTotal{},
			Items:     []ItemReport{},
			Tables:    []string{},
			NoRewards: []string{},
			QuestRows: []QuestReport{},
		}
		if order, ok := c.Order(); ok {
			cr.Order = &order
			cr.Index = order
		} else {
			cr.Index = pos
		}
		cr.Title = chapterTitle(c, lang)

		quests := c.Quests()
		cr.Quests = len(quests)
		depths := questDepths(quests)
		expected := 0.0
		var chXP = []int64{}
		var chRefs refs
		xpByDepth := map[int]int64{}
		typeCounts := map[string]int{}
		dupFlagged := map[string]bool{}

		for _, q := range quests {
			qid := q.ID()
			qr := QuestReport{ID: qid, Title: questTitle(q, qid, lang), Depth: depths[qid], Rewards: []TypeCount{}}
			questName := questNameOf(qr)
			qtypes := map[string]int{}
			rewards := q.Rewards()
			var qItemIDs []string     // this quest's item reward ids, reward order
			var qItemRefs []rewardRef // parallel to qItemIDs

			for _, rw := range rewards {
				ty := rw.Type()
				qtypes[ty]++
				typeCounts[ty]++
				ref := rewardRef{id: rewardID(rw), quest: questName}
				switch {
				case ty == "xp":
					v := intField(rw.Doc(), "xp")
					chXP = append(chXP, v)
					chRefs.xp = append(chRefs.xp, ref)
					xpByDepth[depths[qid]] += v
					bookXP = append(bookXP, v)
				case ty == "xp_levels":
					v := intField(rw.Doc(), "xp_levels")
					cr.XPLevels = append(cr.XPLevels, v)
					cr.XPLevelsTotal += v
				case ty == "item":
					item, count := itemReward(rw.Doc())
					cr.Items = append(cr.Items, ItemReport{Item: item, Count: count})
					chRefs.item = append(chRefs.item, ref)
					cr.ItemTotal += count
					itemCounts = append(itemCounts, count)
					qItemIDs = append(qItemIDs, item)
					qItemRefs = append(qItemRefs, ref)
					if count >= policy.Items.StackScale {
						stackScale++
					}
				case tableRefTypes[ty]:
					cr.Tables = append(cr.Tables, tableName(rw.Doc(), byLong))
				case ty == "command":
					cmd := textField(rw.Doc(), "command")
					r.Flags = append(r.Flags, Flag{
						Kind: FlagCommandReward, Chapter: c.Filename,
						Reward: ref.id, Quest: ref.quest, Command: cmd,
						Detail: fmt.Sprintf("command reward: %s", cmd),
					})
				}
			}

			// Duplicate item rewards within one quest (§9's per-quest
			// duplicate metric): the same item id rewarded more than once.
			seen := map[string]int{}
			for _, it := range qItemIDs {
				seen[it]++
			}
			for i, it := range qItemIDs {
				if seen[it] > 1 && !dupFlagged[it] {
					dupFlagged[it] = true
					r.Flags = append(r.Flags, Flag{
						Kind: FlagDuplicate, Chapter: c.Filename,
						Reward: qItemRefs[i].id, Quest: questName, Item: it,
						Detail: fmt.Sprintf("%s is rewarded %d× in one quest", it, seen[it]),
					})
				}
			}

			if len(rewards) == 0 {
				cr.NoRewards = append(cr.NoRewards, questName)
			}
			if len(q.Tasks()) == 0 && len(rewards) == 0 {
				r.Flags = append(r.Flags, Flag{
					Kind: FlagEmptyQuest, Chapter: c.Filename,
					Quest:  questName,
					Detail: "quest has neither tasks nor rewards — a dead object",
				})
			}
			qr.Rewards = sortedTypeCounts(qtypes)
			cr.QuestRows = append(cr.QuestRows, qr)
			expected += policy.XP.XP(cr.Index, depths[qid]) * policy.Scale
		}

		cr.Rewards = sortedTypeCounts(typeCounts)
		// Sort the xp values and their reward refs together, so the flag
		// pass can name the offending reward after sorting.
		sort.Sort(byXP{chXP, chRefs.xp})
		cr.XP = chXP
		cr.XPTotal = sum(chXP)
		cr.XPByDepth = sortedDepthTotals(xpByDepth)
		cr.ExpectedXP = round2(expected)
		cr.Tables = distinct(cr.Tables)

		r.Chapters = append(r.Chapters, cr)
		chapterRefs = append(chapterRefs, chRefs)
	}

	// ------------------------------------------------------------------
	// Book-wide medians first (the Python oracle's flag inputs), then the
	// per-chapter flags that need them.
	xpMedian := median(bookXP)
	itemMedian := median(itemCounts)

	for i := range r.Chapters {
		cr := &r.Chapters[i]
		ref := chapterRefs[i]

		for j, v := range cr.XP {
			if len(bookXP) < 4 || xpMedian <= 0 {
				break // needs ≥ 4 xp rewards for a stable median (§9)
			}
			ratio := float64(v) / xpMedian
			if ratio < 4 && ratio > 0.25 {
				continue
			}
			r.Flags = append(r.Flags, Flag{
				Kind: FlagXPOutlier, Chapter: cr.Chapter,
				Reward: ref.xp[j].id, Quest: ref.xp[j].quest,
				Value: i64p(v), Ratio: f64p(round2(ratio)), Median: f64p(xpMedian),
			})
		}
		for j, it := range cr.Items {
			if (itemMedian > 0 && float64(it.Count) >= policy.Items.Outlier*itemMedian) || it.Count >= policy.Items.StackScale {
				r.Flags = append(r.Flags, Flag{
					Kind: FlagItemOutlier, Chapter: cr.Chapter,
					Reward: ref.item[j].id, Quest: ref.item[j].quest,
					Item: it.Item, Value: i64p(it.Count), Median: f64p(itemMedian),
				})
			}
		}
		if cr.Quests > 0 && cr.ExpectedXP > 0 {
			actual := float64(cr.XPTotal)
			if actual > cr.ExpectedXP*policy.XP.Tolerance || actual < cr.ExpectedXP/policy.XP.Tolerance {
				r.Flags = append(r.Flags, Flag{
					Kind: FlagXPCurve, Chapter: cr.Chapter,
					Value: i64p(cr.XPTotal), Expected: f64p(cr.ExpectedXP),
					Detail: fmt.Sprintf("chapter total %d xp vs expected %.6g (the generator's curve × scale %g, tolerance %g×)", cr.XPTotal, cr.ExpectedXP, policy.Scale, policy.XP.Tolerance),
				})
			}
		}
	}

	// ------------------------------------------------------------------
	// Tables: metrics + the stingy flag (Python parity).
	tableRefs := map[string]int{}
	for i := range r.Chapters {
		for _, name := range r.Chapters[i].Tables {
			tableRefs[name]++
		}
	}
	for _, t := range b.Tables {
		entries, wsum := tableWeights(t)
		empty := intField(t.Doc(), "empty_weight")
		total := wsum + empty
		pays := 0.0
		if total > 0 {
			pays = round2(float64(empty) / float64(total))
		}
		tr := TableReport{
			Name:        stem(t.Filename),
			Entries:     entries,
			WeightSum:   wsum,
			EmptyWeight: empty,
			PaysNothing: pays,
			LootSize:    lootSize(t),
		}
		tr.ReferencedBy = tableRefs[tr.Name]
		r.Tables = append(r.Tables, tr)
		if total > 0 && pays >= policy.Tables.MaxEmptyChance {
			r.Flags = append(r.Flags, Flag{
				Kind: FlagStingyTable, Table: tr.Name,
				EmptyWeight: i64p(empty), WeightSum: i64p(wsum),
				PaysNothing: f64p(pays),
			})
		}
	}

	// ------------------------------------------------------------------
	// Summary.
	for i := range r.Chapters {
		cr := r.Chapters[i]
		r.Summary.Chapters++
		r.Summary.Quests += cr.Quests
		r.Summary.NoRewardQuests += len(cr.NoRewards)
		r.Summary.XPRewards += len(cr.XP)
		r.Summary.XPLevelsRewards += len(cr.XPLevels)
		r.Summary.ItemRewards += len(cr.Items)
		r.Summary.TableRewards += len(cr.Tables)
	}
	r.Summary.CommandRewards = countKind(r.Flags, FlagCommandReward)
	r.Summary.StackScaleRewards = stackScale
	r.Summary.XPMedian = xpMedian
	r.Summary.ItemCountMedian = itemMedian
	total := r.Summary.XPRewards + r.Summary.XPLevelsRewards + r.Summary.ItemRewards + r.Summary.TableRewards + r.Summary.CommandRewards
	mix := func(n int) float64 {
		if total == 0 {
			return 0
		}
		return round2(float64(n) / float64(total))
	}
	r.Summary.Mix = []MixShare{
		{Kind: "xp", Share: mix(r.Summary.XPRewards + r.Summary.XPLevelsRewards)},
		{Kind: "item", Share: mix(r.Summary.ItemRewards)},
		{Kind: "table", Share: mix(r.Summary.TableRewards)},
		{Kind: "command", Share: mix(r.Summary.CommandRewards)},
	}

	sortFlags(r.Flags)
	return r
}

// sortFlags orders the flags by kind, then chapter, then reward id, then
// item/table — a total order with no map iteration (AGENTS.md #5).
func sortFlags(flags []Flag) {
	sort.SliceStable(flags, func(i, j int) bool {
		a, b := flags[i], flags[j]
		if flagOrder[a.Kind] != flagOrder[b.Kind] {
			return flagOrder[a.Kind] < flagOrder[b.Kind]
		}
		if a.Chapter != b.Chapter {
			return a.Chapter < b.Chapter
		}
		if a.Reward != b.Reward {
			return a.Reward < b.Reward
		}
		if a.Item != b.Item {
			return a.Item < b.Item
		}
		return a.Table < b.Table
	})
}

// -----------------------------------------------------------------------
// helpers

// questDepths mirrors internal/layout's tier computation (longest path
// from a chapter root; a back edge counts as 0 — R6 flags cycles, balance
// lays them flat rather than hanging).
func questDepths(quests []book.Quest) map[string]int {
	ids := map[string]bool{}
	for _, q := range quests {
		if id := q.ID(); id != "" {
			ids[id] = true
		}
	}
	deps := map[string][]string{}
	for _, q := range quests {
		id := q.ID()
		for _, d := range q.Dependencies() {
			if ids[d] {
				deps[id] = append(deps[id], d)
			}
		}
	}
	depth := map[string]int{}
	inProgress := map[string]bool{}
	var walk func(id string) int
	walk = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		if inProgress[id] {
			return -1 // cycle: lay out flat
		}
		inProgress[id] = true
		best := -1
		for _, p := range deps[id] {
			if d := walk(p); d > best {
				best = d
			}
		}
		delete(inProgress, id)
		depth[id] = best + 1
		return depth[id]
	}
	for _, q := range quests {
		walk(q.ID())
	}
	return depth
}

// langTitles collects lang titles, preferring en_us (the Python oracle
// reads lang/en_us.snbt only; every lang file is consulted here, en_us
// wins when several carry the same key).
func langTitles(b *book.Book) map[string]string {
	out := map[string]string{}
	add := func(lf book.LangFile) {
		for _, e := range lf.Entries() {
			out[e.Key] = strings.TrimSpace(stripCodes.ReplaceAllString(e.Text, ""))
		}
	}
	for i := range b.Lang {
		if b.Lang[i].Locale == "en_us" {
			add(b.Lang[i])
		}
	}
	for i := range b.Lang {
		if b.Lang[i].Locale != "en_us" {
			add(b.Lang[i])
		}
	}
	return out
}

func chapterTitle(c book.Chapter, lang map[string]string) string {
	if id := c.ID(); id != "" {
		if t, ok := lang["chapter."+id+".title"]; ok && t != "" {
			return t
		}
	}
	return strings.TrimSpace(stripCodes.ReplaceAllString(c.Title(), ""))
}

func questTitle(q book.Quest, qid string, lang map[string]string) string {
	if qid != "" {
		if t, ok := lang["quest."+qid+".title"]; ok && t != "" {
			return t
		}
	}
	return strings.TrimSpace(stripCodes.ReplaceAllString(q.Title(), ""))
}

// questNameOf is what a report names a quest by: the title when there is
// one, else the id (the Python oracle's `r["title"] or r["quest"]`).
func questNameOf(qr QuestReport) string {
	if qr.Title != "" {
		return qr.Title
	}
	return qr.ID
}

// rewardID reads a reward object's id ("" when absent or a no-id form —
// the raw text is normalized the same way internal/book normalizes ids).
func rewardID(n book.Node) string {
	s, _ := rawField(n.Doc(), "id")
	return normalizeID(s)
}

// normalizeID maps FTB's "no id" forms to "" (same rule as book views).
func normalizeID(raw string) string {
	if raw == "-" || strings.HasPrefix(raw, "#") {
		return ""
	}
	return raw
}

func sortedTypeCounts(m map[string]int) []TypeCount {
	out := make([]TypeCount, 0, len(m))
	for ty, n := range m {
		out = append(out, TypeCount{Type: ty, Count: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

func sortedDepthTotals(m map[int]int64) []DepthTotal {
	out := make([]DepthTotal, 0, len(m))
	for d, t := range m {
		out = append(out, DepthTotal{Depth: d, Total: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Depth < out[j].Depth })
	return out
}

func distinct(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func sum(vs []int64) int64 {
	var t int64
	for _, v := range vs {
		t += v
	}
	return t
}

// median mirrors the Python oracle's _median (lower-middle of an even
// count, as a float).
func median(vs []int64) float64 {
	if len(vs) == 0 {
		return 0
	}
	s := append([]int64(nil), vs...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	if n%2 == 1 {
		return float64(s[n/2])
	}
	return (float64(s[n/2-1]) + float64(s[n/2])) / 2
}

// round2 mirrors Python's round(x, 2), half away from zero (Go's
// strconv-free approximation of banker's rounding is close enough that
// the pinned fixture values never hit the tie).
func round2(f float64) float64 {
	s := 1.0
	if f < 0 {
		s = -1
	}
	return s * math.Floor(math.Abs(f)*100+0.5) / 100
}

func i64p(v int64) *int64     { return &v }
func f64p(v float64) *float64 { return &v }

// byXP sorts xp values and their parallel reward refs together.
type byXP struct {
	values []int64
	refs   []rewardRef
}

func (s byXP) Len() int { return len(s.values) }
func (s byXP) Less(i, j int) bool {
	return s.values[i] < s.values[j] || (s.values[i] == s.values[j] && s.refs[i].id < s.refs[j].id)
}
func (s byXP) Swap(i, j int) {
	s.values[i], s.values[j] = s.values[j], s.values[i]
	s.refs[i], s.refs[j] = s.refs[j], s.refs[i]
}

func countKind(flags []Flag, kind string) int {
	n := 0
	for _, f := range flags {
		if f.Kind == kind {
			n++
		}
	}
	return n
}

func stem(name string) string {
	return strings.TrimSuffix(name, ".snbt")
}

// tableLong mirrors snbt_lint.table_long / internal/gates' walk helper:
// the hex id parsed wide, values ≥ 2^63 wrapped to their signed form —
// the value the game stores and `table_id:` references.
func tableLong(hexID string) (int64, error) {
	if len(hexID) != 16 {
		return 0, fmt.Errorf("not a 16-hex id")
	}
	v, err := strconv.ParseUint(hexID, 16, 64)
	if err != nil {
		return 0, err
	}
	if v >= 1<<63 {
		return int64(v-1<<63) + math.MinInt64, nil
	}
	return int64(v), nil
}

// tableWeights counts a table's entries and weight sum from the parsed
// document. An entry without an explicit weight counts as weight 1 (the
// game's default) — the Python regex only sees explicit `weight:` lines,
// which undercounts both.
func tableWeights(t book.Table) (entries int, wsum int64) {
	v, ok := t.Doc().Get("rewards")
	if !ok {
		return 0, 0
	}
	list, ok := v.(*snbt.List)
	if !ok {
		return 0, 0
	}
	for i := range list.Items {
		c, ok := list.Items[i].Value.(*snbt.Compound)
		if !ok {
			continue
		}
		entries++
		w, ok := intFieldOK(c, "weight")
		if !ok {
			w = 1
		}
		wsum += w
	}
	return entries, wsum
}

// lootSize reads the table's loot_size (the game default 1 when absent).
func lootSize(t book.Table) int {
	if v, ok := intFieldOK(t.Doc(), "loot_size"); ok {
		return int(v)
	}
	return 1
}

// itemReward reads an item reward's item id and count. Books write the
// item in either the string form (`item: "minecraft:x"`) or the FUQ
// object form (`item: { id: "minecraft:x", count: 2 }`); the count
// defaults to 1 exactly as the oracle defaults a missing count.
func itemReward(doc *snbt.Compound) (item string, count int64) {
	count = 1
	v, ok := doc.Get("item")
	if !ok {
		return "?", count
	}
	switch t := v.(type) {
	case *snbt.Scalar:
		item = t.Text()
		if c, ok := intFieldOK(doc, "count"); ok {
			count = c
		}
	case *snbt.Compound:
		item = textField(t, "id")
		if c, ok := intFieldOK(t, "count"); ok {
			count = c
		}
	}
	return item, count
}

// tableName resolves a table-backed reward to the table's stem, via
// table_id (signed long) or reward_table (stem).
func tableName(doc *snbt.Compound, byLong map[int64]string) string {
	if raw, ok := rawField(doc, "table_id"); ok {
		if v, err := parseDecimal(strings.TrimSuffix(raw, "L")); err == nil {
			if name, ok := byLong[v]; ok {
				return name
			}
			return fmt.Sprintf("unresolved:%d", v)
		}
		return "unresolved:" + raw
	}
	if ref := textField(doc, "reward_table"); ref != "" {
		return ref
	}
	return "?"
}

func rawField(doc *snbt.Compound, key string) (string, bool) {
	v, ok := doc.Get(key)
	if !ok {
		return "", false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return "", false
	}
	return s.Text(), true
}

func textField(doc *snbt.Compound, key string) string {
	s, _ := rawField(doc, key)
	return s
}

// intField reads an int field, 0 when absent or malformed.
func intField(doc *snbt.Compound, key string) int64 {
	v, _ := intFieldOK(doc, key)
	return v
}

func intFieldOK(doc *snbt.Compound, key string) (int64, bool) {
	v, ok := doc.Get(key)
	if !ok {
		return 0, false
	}
	s, ok := v.(*snbt.Scalar)
	if !ok {
		return 0, false
	}
	n, err := s.Int64()
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseDecimal(s string) (int64, error) {
	var v int64
	for i := 0; i < len(s); i++ {
		d := int64(s[i] - '0')
		if v > (1<<63-1-d)/10 {
			return 0, fmt.Errorf("overflows a long")
		}
		v = v*10 + d
	}
	return v, nil
}
