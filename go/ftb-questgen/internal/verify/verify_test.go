package verify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"ftb-questgen/internal/book"
	"ftb-questgen/internal/bridge"
)

func fixtureBook(t *testing.T) []DiskChapter {
	t.Helper()
	b, err := book.Load(filepath.Join("..", "..", "testdata", "verify", "book"))
	if err != nil {
		t.Fatalf("load fixture book: %v", err)
	}
	return DiskChapters(b)
}

func payload(t *testing.T, name string) map[string]LiveChapter {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "verify", "payloads", name))
	if err != nil {
		t.Fatal(err)
	}
	live, err := ParsePayload(data)
	if err != nil {
		t.Fatal(err)
	}
	return live
}

func statusOf(rep *Report, chapter string) string {
	for _, r := range rep.Chapters {
		if r.Chapter == chapter {
			return r.Status
		}
	}
	return "<absent>"
}

// TestVerifyReconcilePayloads is the M8 acceptance: verify reproduces the
// Python findings from recorded GET /quests payloads — missing, re-id'd,
// blank title, group fallback, quest count and extra all exercised, plus
// the two fallback matches (by title, by id) and the clean book.
func TestVerifyReconcilePayloads(t *testing.T) {
	disk := fixtureBook(t)
	if len(disk) != 3 {
		t.Fatalf("disk chapters = %d, want 3 (alpha, beta, gamma)", len(disk))
	}

	cases := []struct {
		name      string
		payload   string
		statuses  map[string]string // chapter -> status; omitted chapters must be ok
		wantExtra []string
		wantOK    bool
	}{
		{name: "clean", payload: "clean.json", wantOK: true},
		{name: "missing gamma", payload: "missing.json",
			statuses: map[string]string{"gamma": StatusMissing}, wantOK: false},
		{name: "re-id'd beta", payload: "reid.json",
			statuses: map[string]string{"beta": StatusReID}, wantOK: false},
		{name: "blank title", payload: "blank_title.json",
			statuses: map[string]string{"alpha": StatusBlankTitle}, wantOK: false},
		{name: "group fallback", payload: "group_fallback.json",
			statuses: map[string]string{"beta": StatusGroupFallback}, wantOK: false},
		{name: "quest count", payload: "quest_count.json",
			statuses: map[string]string{"gamma": StatusQuestCount}, wantOK: false},
		{name: "extra", payload: "extra.json",
			statuses: map[string]string{"alpha": StatusOK}, wantExtra: []string{"delta"}, wantOK: false},
		// The oracle's by-title fallback fires before by-id: a renamed
		// chapter reads re-id'd, and the renamed name is still an extra
		// (the stale name is loaded too) — both are Python parity.
		{name: "renamed file, same id (by title)", payload: "renamed.json",
			statuses:  map[string]string{"gamma": StatusReID},
			wantExtra: []string{"gamma2"}, wantOK: false},
		{name: "renamed file, new id (by title)", payload: "renamed_reid.json",
			statuses:  map[string]string{"beta": StatusReID},
			wantExtra: []string{"beta_v2"}, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			live := payload(t, tc.payload)
			rep := Reconcile(disk, live)
			for chapter, want := range tc.statuses {
				if got := statusOf(rep, chapter); got != want {
					t.Errorf("%s status = %q, want %q", chapter, got, want)
				}
			}
			for _, r := range rep.Chapters {
				want, pinned := tc.statuses[r.Chapter]
				if !pinned && r.Status != StatusOK {
					t.Errorf("%s status = %q, want ok", r.Chapter, r.Status)
				}
				_ = want
			}
			if len(rep.Extra) != len(tc.wantExtra) {
				t.Fatalf("extras = %v, want %v", rep.Extra, tc.wantExtra)
			}
			for i, name := range tc.wantExtra {
				if rep.Extra[i].Chapter != name || rep.Extra[i].Status != StatusExtra {
					t.Errorf("extra[%d] = %+v, want %s", i, rep.Extra[i], name)
				}
			}
			if rep.OK != tc.wantOK {
				t.Errorf("rep.OK = %v, want %v", rep.OK, tc.wantOK)
			}
		})
	}
}

// TestVerifyQuestCountDetail pins the quest-count row's detail line.
func TestVerifyQuestCountDetail(t *testing.T) {
	disk := fixtureBook(t)
	rep := Reconcile(disk, payload(t, "quest_count.json"))
	for _, r := range rep.Chapters {
		if r.Status == StatusQuestCount {
			if r.Detail != "quests: disk 3, live 2" {
				t.Errorf("quest-count detail = %q, want \"quests: disk 3, live 2\"", r.Detail)
			}
			return
		}
	}
	t.Fatal("no quest-count row")
}

// TestVerifyPythonParityPinnedShape pins the row shape the Python oracle
// prints (verify_load.py --json: chapter, status, disk_id, live_id, title,
// group) — field names and statuses are the oracle's contract.
func TestVerifyPythonParityPinnedShape(t *testing.T) {
	disk := fixtureBook(t)
	live := payload(t, "reid.json")
	rep := Reconcile(disk, live)
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(data, &struct {
		Chapters *[]map[string]any `json:"chapters"`
	}{&rows}); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		"beta": {"chapter": "beta", "status": "re-id'd", "disk_id": "2B2B2B2B2B2B2B2B", "live_id": "9B9B9B9B9B9B9B9B"},
	}
	for _, row := range rows {
		name, _ := row["chapter"].(string)
		w, ok := want[name]
		if !ok {
			continue
		}
		for k, v := range w {
			got, ok := row[k]
			if !ok {
				t.Errorf("row %s missing key %q (the Python --json shape)", name, k)
				continue
			}
			if got != v {
				t.Errorf("row %s %q = %v, want %v", name, k, got, v)
			}
		}
		delete(want, name)
	}
	for name := range want {
		t.Errorf("row %s missing from the report", name)
	}
}

// TestVerifyFetchLocalListener exercises the two GETs over a local
// listener (127.0.0.1 only, the PLAN §4 rule) — the fetch layer's contract,
// with recorded payload bytes behind it.
func TestVerifyFetchLocalListener(t *testing.T) {
	quests, err := os.ReadFile(filepath.Join("..", "..", "testdata", "verify", "payloads", "clean.json"))
	if err != nil {
		t.Fatal(err)
	}
	health := []byte(`{"questsLoaded": true, "readOnly": false, "protocolVersion": 1}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok123" {
			t.Errorf("Authorization = %q, want bearer tok123", got)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/health":
			w.Write(health)
		case "/quests":
			w.Write(quests)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := bridge.Config{Port: portOf(t, srv.URL), Token: "tok123"}
	hv, qb, err := Fetch(cfg, srv.URL, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if hv["questsLoaded"] != true {
		t.Errorf("health = %v", hv)
	}
	live, err := ParsePayload(qb)
	if err != nil {
		t.Fatal(err)
	}
	disk := fixtureBook(t)
	rep := Reconcile(disk, live)
	rep.Health = hv
	if !rep.OK {
		t.Errorf("clean payload via HTTP reconciles dirty: %v", rep.Chapters)
	}

	// Error path: a missing route surfaces as the unreachable tier's error,
	// never a panic or a silent empty report.
	if _, _, err := Fetch(cfg, srv.URL, srv.Client()); err != nil {
		t.Errorf("the happy path broke: %v", err)
	}
	bad := bridge.Config{Port: portOf(t, srv.URL), Token: "tok123"}
	if _, _, err := Fetch(bad, srv.URL+"/nope", srv.Client()); err == nil {
		t.Error("fetch against a wrong base must error (unreachable tier)")
	}
}

func portOf(t *testing.T, rawURL string) int {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rawURL, err)
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("port from %q: %v", rawURL, err)
	}
	return p
}
