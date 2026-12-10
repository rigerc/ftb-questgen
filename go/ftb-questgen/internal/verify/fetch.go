package verify

// The live side: the two GETs over the quest bridge's HTTP API
// (PLAN.md §6.10). The bridge listens on 127.0.0.1 only (the portability
// contract, §4), and the tests never dial one — recorded payloads carry
// the reconciliation; a local listener exercises the fetch layer's error
// paths (AGENTS.md boundaries: offline tests, local listeners allowed).

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"ftb-questgen/internal/bridge"
)

// DefaultTimeout is the per-request window; the game's bridge answers in
// milliseconds when it answers at all.
const DefaultTimeout = 10 * time.Second

// Fetch performs the two GETs against the bridge named by cfg and returns
// the /health object and the raw /quests body. base overrides the default
// http://127.0.0.1:<port> (tests point it at a local listener); an empty
// client means DefaultTimeout.
func Fetch(cfg bridge.Config, base string, hc *http.Client) (health map[string]any, quests []byte, err error) {
	if base == "" {
		base = fmt.Sprintf("http://127.0.0.1:%d", cfg.Port)
	}
	if hc == nil {
		hc = &http.Client{Timeout: DefaultTimeout}
	}
	hv, err := getJSON(hc, base, "/health", cfg.Token)
	if err != nil {
		return nil, nil, fmt.Errorf("health: %w", err)
	}
	qb, err := getRaw(hc, base, "/quests", cfg.Token)
	if err != nil {
		return nil, nil, fmt.Errorf("quests: %w", err)
	}
	return hv, qb, nil
}

func getJSON(hc *http.Client, base, path, token string) (map[string]any, error) {
	body, err := getRaw(hc, base, path, token)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

func getRaw(hc *http.Client, base, path, token string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<24))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	return body, nil
}
