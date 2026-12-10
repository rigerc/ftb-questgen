package emit

// Field setters for newly built documents. Content here is always NEW (the
// canonical dump sorts fields alphabetically anyway, so insertion order is
// irrelevant); the trivia fields stay zero because snbt.Dump renders purely
// from keys and values.

import (
	"ftb-questgen/internal/snbt"
)

func setField(doc *snbt.Compound, key string, v snbt.Value) {
	for i := range doc.Fields {
		if doc.Fields[i].Key == key {
			doc.Fields[i].Value = v
			doc.Fields[i].KeyRaw = key
			return
		}
	}
	doc.Fields = append(doc.Fields, snbt.Field{Key: key, KeyRaw: key, Infix: " ", Value: v})
}

func setString(doc *snbt.Compound, key, s string) {
	sc := snbt.NewString(s)
	setField(doc, key, &sc)
}

func setInt(doc *snbt.Compound, key string, v int) {
	sc := snbt.NewInt(v)
	setField(doc, key, &sc)
}

func setLong(doc *snbt.Compound, key string, v int64) {
	sc := snbt.NewLong(v)
	setField(doc, key, &sc)
}

func setFloat(doc *snbt.Compound, key string, v float64) {
	sc := snbt.NewFloat(v)
	setField(doc, key, &sc)
}

func setDouble(doc *snbt.Compound, key string, v float64) {
	sc := snbt.NewDouble(v)
	setField(doc, key, &sc)
}

func setBool(doc *snbt.Compound, key string, b bool) {
	sc := snbt.NewBool(b)
	setField(doc, key, &sc)
}

func setEmptyList(doc *snbt.Compound, key string) {
	setField(doc, key, &snbt.List{})
}

func appendQuest(chapter *snbt.Compound, q *snbt.Compound) {
	// The quests list is always present (chapterDoc sets it empty).
	v, _ := chapter.Get("quests")
	list := v.(*snbt.List)
	list.Items = append(list.Items, snbt.Item{Value: q})
}
