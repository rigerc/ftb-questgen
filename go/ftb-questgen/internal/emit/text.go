package emit

// Text templating (PLAN.md §8 Prose): titles and subtitles are templated
// from item names; description lines are whatever the spec carries — drafts
// carry `TODO:<key>` placeholder tokens, which pass through as-is and which
// the lint flags (R9, WARN) when they reach a book. That is by design: a
// draft book is exactly where placeholders are expected.

import (
	"strings"

	"ftb-questgen/internal/spec"
	"ftb-questgen/internal/style"
)

// chapterText builds a chapter's style-neutral text payload. The quest
// order is the document order, aligned with Build's loop.
func chapterText(c *spec.Chapter) style.Text {
	title := c.Title
	if title == "" {
		title = prettify(c.Filename)
	}
	// An untitled group renders blank in the sidebar (gates R18, hard) —
	// the group takes the chapter's resolved title when the spec authors
	// none, the same templating policy the chapter title itself follows.
	groupTitle := c.GroupTitle
	if groupTitle == "" {
		groupTitle = title
	}
	var subtitle []string
	if c.Subtitle != "" {
		subtitle = []string{c.Subtitle}
	}
	text := style.Text{Title: title, Subtitle: subtitle, GroupTitle: groupTitle}
	for _, q := range c.Quests {
		text.Quests = append(text.Quests, questText(q))
	}
	return text
}

// questText resolves one quest's text:
//
//	title     authored title → first item task's item name → prettified
//	          spec id (the §1.8 fallback precedent: a quest without a title
//	          displays as its first task's item id, and the spec id is
//	          always available)
//	subtitle  authored subtitle → "Craft or collect: <Name>" when the
//	          quest's first task is an item task (derive_donor's draft
//	          wording) → "" (omitted)
//	desc      the spec's lines as-is
func questText(q *spec.Quest) style.QuestText {
	itemID, _, hasItem := firstItemTask(q)
	text := style.QuestText{Desc: append([]string(nil), q.Description...)}
	if q.Title != "" {
		text.Title = q.Title
	} else if hasItem {
		text.Title = prettify(itemID)
	} else {
		text.Title = prettify(q.ID)
	}
	if q.Subtitle != "" {
		text.Subtitle = q.Subtitle
	} else if hasItem {
		text.Subtitle = "Craft or collect: " + prettify(itemID)
	}
	return text
}

func firstItemTask(q *spec.Quest) (itemID string, count *int64, ok bool) {
	for _, t := range q.Tasks {
		if t.Type != "item" {
			continue
		}
		if id, c, found := t.ItemOf(); found {
			return id, c, true
		}
	}
	return "", nil, false
}

// prettify turns an id into a human-ish label, mirroring FUQ
// derive_chapter.py::prettify (the reference the templated titles come
// from): strip the namespace, `_` → space, capitalize each word. Python's
// str.title() also lowercases the rest; the generator's item ids are
// already lowercase, so capitalizing the first letter of each word is the
// same result for everything it is fed here.
func prettify(id string) string {
	path := id
	if i := strings.IndexByte(id, ':'); i >= 0 {
		path = id[i+1:]
	}
	words := strings.Split(path, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}
