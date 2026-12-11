package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The default independent source is a real, keyless gold-market quote. Kraken
// PAXG is a gold-backed token whose last trade tracks spot XAUUSD closely, so a
// 0.5% drift check against it is meaningful. Override with PRICE_CROSS_CHECK_URL
// (a JSON endpoint exposing `price`) when a deployment prefers another source.
const defaultCrossCheckURL = "https://api.kraken.com/0/public/Ticker?pair=PAXGUSD"

func fetchCrossCheck(ctx context.Context, client *http.Client, override string) (float64, string, error) {
	endpoint := strings.TrimSpace(override)
	if endpoint == "" {
		endpoint = defaultCrossCheckURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, "", fmt.Errorf("HTTP %s", resp.Status)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 0, "", err
	}
	if failures, ok := payload["error"].([]any); ok && len(failures) > 0 {
		return 0, "", fmt.Errorf("cross-check source: %v", failures)
	}
	source := crossCheckSource(endpoint)
	if result, ok := payload["result"].(map[string]any); ok {
		for _, key := range []string{"PAXGUSD", "XAUUSD", "XAU/USD"} {
			ticker, ok := result[key].(map[string]any)
			if !ok {
				continue
			}
			last, ok := ticker["c"].([]any)
			if !ok || len(last) == 0 {
				continue
			}
			price, ok := parseFloat(last[0])
			if ok && price > 0 {
				return price, source + ":" + key, nil
			}
		}
	}
	if raw, ok := payload["price"]; ok {
		price, ok := parseFloat(raw)
		if ok && price > 0 {
			return price, source, nil
		}
	}
	if msg, _ := payload["message"].(string); msg != "" {
		return 0, "", errors.New(msg)
	}
	return 0, "", errors.New("cross-check response has no usable price")
}

func crossCheckSource(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" {
		return "second source"
	}
	return parsed.Hostname()
}

func parseFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}
