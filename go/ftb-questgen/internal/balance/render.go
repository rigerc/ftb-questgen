package balance

import (
	"fmt"
	"strconv"
	"strings"
)

// Render returns the report's textual form — the Python oracle's shape
// (balance_report.py::render), extended with the §9 metrics the regex
// oracle cannot compute. Every number is formatted the same way the JSON
// carries it, so a human diff and a JSON diff agree.
func (r *Report) Render() []string {
	out := []string{fmt.Sprintf("== balance report: %s ==", r.Book)}
	for i := range r.Chapters {
		c := &r.Chapters[i]
		parts := []string{c.Chapter}
		if c.Title != "" {
			parts = append(parts, "("+c.Title+")")
		}
		if c.Order != nil {
			parts = append(parts, fmt.Sprintf("order=%d", *c.Order))
		}
		parts = append(parts, fmt.Sprintf("quests=%d rewards:", c.Quests))
		for _, tc := range c.Rewards {
			parts = append(parts, fmt.Sprintf("%s=%d", tc.Type, tc.Count))
		}
		out = append(out, "  "+strings.Join(parts, "  "))
		if len(c.XP) > 0 {
			out = append(out, fmt.Sprintf("    xp: median=%s values=%s", g(median(c.XP)), ints(c.XP)))
		}
		if len(c.XPLevels) > 0 {
			out = append(out, fmt.Sprintf("    xp_levels: values=%s", ints(c.XPLevels)))
		}
		if c.Quests > 0 {
			out = append(out, fmt.Sprintf("    expected xp: %s (curve at scale %g)", g(c.ExpectedXP), r.Policy.Scale))
		}
		if len(c.Items) > 0 {
			var items []string
			for _, it := range c.Items {
				items = append(items, fmt.Sprintf("%s×%d", it.Item, it.Count))
			}
			counts := make([]int64, 0, len(c.Items))
			for _, it := range c.Items {
				counts = append(counts, it.Count)
			}
			out = append(out, fmt.Sprintf("    items: median=%s  %s", g(median(counts)), strings.Join(items, ", ")))
		}
		if len(c.Tables) > 0 {
			out = append(out, "    tables: "+strings.Join(c.Tables, ", "))
		}
		if len(c.NoRewards) > 0 {
			out = append(out, fmt.Sprintf("    no rewards: %s (counted, not flagged)", strings.Join(c.NoRewards, ", ")))
		}
	}
	for _, t := range r.Tables {
		size := ""
		if t.LootSize > 1 {
			size = fmt.Sprintf(" loot_size=%d", t.LootSize)
		}
		out = append(out, fmt.Sprintf(
			"  table %s: %d entries, weight sum %d, empty_weight %d (pays nothing ~%s)%s refs=%d",
			t.Name, t.Entries, t.WeightSum, t.EmptyWeight, pct(t.PaysNothing), size, t.ReferencedBy))
	}
	s := r.Summary
	out = append(out, fmt.Sprintf(
		"== summary: %d chapters, %d quests, %d xp + %d xp_levels + %d item + %d table + %d command reward(s); xp median %s, item-count median %s ==",
		s.Chapters, s.Quests, s.XPRewards, s.XPLevelsRewards, s.ItemRewards, s.TableRewards, s.CommandRewards,
		g(s.XPMedian), g(s.ItemCountMedian)))
	for _, f := range r.Flags {
		out = append(out, "FLAG "+renderFlag(f))
	}
	out = append(out, fmt.Sprintf("== %d flag(s) — report only, exit is always 0 ==", len(r.Flags)))
	return out
}

// renderFlag formats one flag; the three Python-parity kinds use the
// oracle's exact line shapes, the new kinds the parallel form.
func renderFlag(f Flag) string {
	switch f.Kind {
	case FlagXPOutlier:
		return fmt.Sprintf("%s reward %s (quest %q): %d xp = %sx book median %s",
			f.Chapter, f.Reward, f.Quest, *f.Value, g(*f.Ratio), g(*f.Median))
	case FlagItemOutlier:
		return fmt.Sprintf("%s reward %s (quest %q): %s ×%d (book median %s)",
			f.Chapter, f.Reward, f.Quest, f.Item, *f.Value, g(*f.Median))
	case FlagStingyTable:
		return fmt.Sprintf("table %s: empty_weight %d vs weight sum %d — pays nothing ~%s of the time",
			f.Table, *f.EmptyWeight, *f.WeightSum, pct(*f.PaysNothing))
	case FlagXPCurve:
		return fmt.Sprintf("%s: %s", f.Chapter, f.Detail)
	case FlagEmptyQuest:
		return fmt.Sprintf("%s quest %q: %s", f.Chapter, f.Quest, f.Detail)
	case FlagCommandReward:
		return fmt.Sprintf("%s reward %s (quest %q): runs command %q", f.Chapter, f.Reward, f.Quest, f.Command)
	case FlagDuplicate:
		return fmt.Sprintf("%s reward %s (quest %q): %s", f.Chapter, f.Reward, f.Quest, f.Detail)
	}
	return f.Kind
}

// g formats a float the way the oracle's %g does.
func g(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// pct renders a probability as the oracle's percentage.
func pct(p float64) string {
	return fmt.Sprintf("%.0f%%", p*100)
}

// ints renders a sorted int list the way Go prints a slice: [50 75 400].
func ints(vs []int64) string {
	strs := make([]string, 0, len(vs))
	for _, v := range vs {
		strs = append(strs, strconv.FormatInt(v, 10))
	}
	return "[" + strings.Join(strs, " ") + "]"
}
