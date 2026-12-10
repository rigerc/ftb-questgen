package ids

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestParse pins the Parse contract: 16 hex chars in [0, 2^63), case
// tolerated, everything else rejected — above all a high-bit id, which must
// be an error and never a wrapped value (the M2 acceptance).
func TestParse(t *testing.T) {
	cases := []struct {
		in    string
		want  ID
		noID  bool // ErrNoID: a "-" / "#" no-id form (PLAN.md §1.6)
		fail  bool
		scene string
	}{
		{in: "1B1B1B1B1B1B1B1B", want: 0x1B1B1B1B1B1B1B1B},
		{in: "0000000000000000", want: 0}, // the default-group sentinel
		{in: "0000000000000001", want: 1},
		{in: "7FFFFFFFFFFFFFFF", want: Max},
		{in: "1b1b1b1b1b1b1b1b", want: 0x1B1B1B1B1B1B1B1B}, // FTB parses case-insensitively
		{in: "93DF3A1D114E8021", fail: true, scene: "first hex digit 9 — FTB silently regenerates this"},
		{in: "FFFFFFFFFFFFFFFF", fail: true, scene: "all high bits"},
		{in: "8000000000000000", fail: true, scene: "exactly 2^63"},
		{in: "1B1B1B1B1B1B1B1", fail: true, scene: "15 digits"},
		{in: "1B1B1B1B1B1B1B1BB", fail: true, scene: "17 digits"},
		{in: "1B1B1B1B1B1B1B1G", fail: true, scene: "not hex"},
		{in: "", fail: true, scene: "empty"},
		{in: "-", noID: true, scene: "bare dash: FTB parseCodeString reads this as no id"},
		{in: "#comment-like", noID: true, scene: "#-prefixed: FTB parseCodeString reads this as no id"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.in)
		switch {
		case tc.noID:
			if !errors.Is(err, ErrNoID) {
				t.Errorf("Parse(%q) err = %v, want ErrNoID", tc.in, err)
			}
		case tc.fail:
			if err == nil {
				t.Errorf("Parse(%q) = %s, want error (%s)", tc.in, got.Hex(), tc.scene)
			}
		default:
			if err != nil {
				t.Errorf("Parse(%q): %v", tc.in, err)
			} else if got != tc.want {
				t.Errorf("Parse(%q) = %s, want %s", tc.in, got.Hex(), ID(tc.want).Hex())
			}
		}
	}
}

// TestParseRejectsHighBitAsError spells out the acceptance line: overflow is
// exactly what makes FTB silently regenerate a quest, so a high-bit id must
// be an error, not a wrapped value.
func TestParseRejectsHighBitAsError(t *testing.T) {
	got, err := Parse("93DF3A1D114E8021")
	if err == nil {
		t.Fatalf("Parse accepted a high-bit id: %s", got.Hex())
	}
	wrapped := ID(0x93DF3A1D114E8021 & uint64(Max))
	if got == wrapped {
		t.Fatalf("Parse returned a wrapped value %s instead of an error", got.Hex())
	}
	if !strings.Contains(err.Error(), "2^63") {
		t.Errorf("error does not mention the 2^63 rule: %v", err)
	}
}

// TestNewPinsVector pins the hash construction against the Python reference
// arithmetic: sha256 over the message, first 16 hex digits, sign bit masked.
// New("x", "") hashes "x\x1f"; the vector is the sha256 of that exact byte
// string, so any change to the message format fails here loudly.
func TestNewPinsVector(t *testing.T) {
	if got := New("x", ""); got.Hex() != "0827785853903E59" {
		t.Errorf("New(x, empty) = %s, want 0827785853903E59", got.Hex())
	}
	// The raw digest's first 16 hex digits are 8827785853903E59; the leading
	// 0 here is the sign bit being masked — this vector also pins the mask.
	// The Python oracle's bare-seed form for traceability:
	// ftb_ids.new_id(seed="x") == sha256("x")[:16] == 2D711642B726B044,
	// i.e. New("x", "") would equal it iff the separator were absent.
}

// TestNewDeterministicAndInRange is the property acceptance: same key+seed ⇒
// same id; minting never yields 0 or 1; ids stay in [2, 2^63); distinct
// key/seeds yield distinct ids over a large sample.
func TestNewDeterministicAndInRange(t *testing.T) {
	if New("fixture", "seed-1") != New("fixture", "seed-1") {
		t.Fatal("same key+seed must give the same id")
	}
	seen := map[ID]string{}
	const n = 10000
	for i := 0; i < n; i++ {
		key, seed := fmt.Sprintf("mod-%d", i%50), fmt.Sprintf("run-%d", i)
		id := New(key, seed)
		if !id.Loadable() {
			t.Fatalf("New(%s, %s) = %s is not loadable", key, seed, id.Hex())
		}
		if id < 2 {
			t.Fatalf("New(%s, %s) = %s is in the reserved {0,1} set", key, seed, id.Hex())
		}
		if prev, dup := seen[id]; dup {
			t.Fatalf("id collision between (%s) and (%s)", prev, key+"\x1f"+seed)
		}
		seen[id] = key + "\x1f" + seed
	}
}

// TestRestampPinsVectors pins Restamp byte-for-byte against
// restamp_book.build_remap via ftb_ids.new_id(seed="<key>:<old>"): the
// merged golden book (testdata/books/merged) was restamped by the Python
// tool with key "golden", and its ids must be reproducible here.
func TestRestampPinsVectors(t *testing.T) {
	cases := map[string]string{ // old id -> expected new id (from the oracle)
		"7C2B54A950662844": "06F1298A9D324538", // chapter id in the merged golden
		"1A1A1A1A1A1A1AA1": "735E58083A7BF2F2",
		"1A1A1A1A1A1A1AA2": "3F7A6B005F22C8B3",
		"1A1A1A1A1A1A1AA3": "21B16D5CD628A5E9",
		"4444444444444444": "4E53AF32208B521B",
		"2222222222222222": "1A4E6E2EC8B6B3C8",
		"1111111111111111": "6DFF839D9DD5987D",
	}
	for old, want := range cases {
		if got := Restamp(old, "golden", ""); got.Hex() != want {
			t.Errorf("Restamp(%s, golden) = %s, want %s", old, got.Hex(), want)
		}
	}
}

// TestRestampStableAndDistinct is the restamp acceptance: a re-run is stable,
// different keys differ, and the results are always loadable.
func TestRestampStableAndDistinct(t *testing.T) {
	old := []string{"7C2B54A950662844", "1A1A1A1A1A1A1AA1", "1A1A1A1A1A1A1AA2", "2222222222222222"}
	first := map[string]string{}
	for _, o := range old {
		first[o] = Restamp(o, "mod-a", "").Hex()
		if !IsLoadable(first[o]) {
			t.Errorf("restamped id %s is not loadable", first[o])
		}
	}
	for _, o := range old {
		if again := Restamp(o, "mod-a", "").Hex(); again != first[o] {
			t.Errorf("re-run changed %s: %s -> %s", o, first[o], again)
		}
		if other := Restamp(o, "mod-b", "").Hex(); other == first[o] {
			t.Errorf("different keys gave the same id for %s", o)
		}
	}
	// A seed must make runs over the same key distinct and stay stable.
	if Restamp(old[0], "mod-a", "run-2") == Restamp(old[0], "mod-a", "") {
		t.Error("seed did not change the restamp")
	}
	if Restamp(old[0], "mod-a", "run-2") != Restamp(old[0], "mod-a", "run-2") {
		t.Error("seeded restamp is not stable")
	}
	// Even an unloadable old id restamps to a loadable one (the whole point).
	if got := Restamp("93DF3A1D114E8021", "mod-a", ""); !IsLoadable(got.Hex()) {
		t.Errorf("restamping a high-bit id gave %s", got.Hex())
	}
}

// TestRepairPinsVectors pins Repair against ftb_ids.safe_hexid (the
// selftest's assertions, verbatim).
func TestRepairPinsVectors(t *testing.T) {
	cases := []struct{ in, want string }{
		{"93DF3A1D114E8021", "13DF3A1D114E8021"}, // sign bit cleared
		{"143AD406A3C93E7D", "143AD406A3C93E7D"}, // low id untouched
		{"0000000000000000", "0000000000000001"}, // 0 lifts to 1
		{"93df3a1d114e8021", "13DF3A1D114E8021"}, // lower case in, upper case out
	}
	for _, tc := range cases {
		got, err := Repair(tc.in)
		if err != nil {
			t.Errorf("Repair(%s): %v", tc.in, err)
		} else if got != tc.want {
			t.Errorf("Repair(%s) = %s, want %s", tc.in, got, tc.want)
		}
	}
	if _, err := Repair("not-hex"); err == nil {
		t.Error("Repair accepted a non-hex string")
	}
}

// TestIsLoadablePinsSelftest mirrors ftb_ids.is_loadable as used by the
// Python selftest: all ids minted by new_id must pass it.
func TestIsLoadable(t *testing.T) {
	if !IsLoadable("143AD406A3C93E7D") {
		t.Error("a 16-digit uppercase low id is loadable")
	}
	if IsLoadable("93DF3A1D114E8021") {
		t.Error("a high-bit id is not loadable")
	}
	if IsLoadable("1b1b1b1b1b1b1b1b") {
		t.Error("IsLoadable is the strict uppercase on-disk check; lowercase fails it")
	}
	if IsLoadable("1B1B1B1B1B1B1B1") || IsLoadable("1B1B1B1B1B1B1B1BB") {
		t.Error("wrong-length ids are not loadable")
	}
}

// TestScanUnloadablePinsSelftest is the oracle case from selftest.test_ids,
// verbatim: a quoted high-bit id and a high-bit lang key, sorted.
func TestScanUnloadable(t *testing.T) {
	text := "id: \"93DF3A1D114E8021\"\n\tquest.8D42D68BBF7B1109.title: \"x\""
	want := []string{"8D42D68BBF7B1109", "93DF3A1D114E8021"}
	got := ScanUnloadable(text)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("ScanUnloadable = %v, want %v", got, want)
	}
	if got := ScanUnloadable("id: \"1B1B1B1B1B1B1B1B\"\n\tquest.7C2B54A950662844.title: \"ok\""); len(got) != 0 {
		t.Errorf("clean text flagged: %v", got)
	}
	if got := ScanUnloadable("\tchapter_group.8D42D68BBF7B1109.title: \"g\""); len(got) != 1 {
		t.Errorf("chapter_group lang key missed: %v", got)
	}
}
