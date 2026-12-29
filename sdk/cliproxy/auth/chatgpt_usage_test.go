package auth_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestChatGPTLoginUsage(t *testing.T) {
	now := time.Now()
	account := &auth.Auth{Provider: "codex"}
	state := &auth.ModelState{LastError: &auth.Error{HTTPStatus: 429, Code: "rate_limit_exceeded"}, NextRetryAfter: now.Add(time.Hour)}
	account.ModelStates = map[string]*auth.ModelState{"model": state}
	check := func(at time.Time, expected float64, estimated bool) {
		t.Helper()
		usage := account.ChatGPTUsage(at)
		if usage.RateLimit["primary_window"].UsedPercent != expected || usage.Estimated != estimated {
			t.Fatalf("unexpected usage: %+v", usage)
		}
	}
	check(now, 99, true)
	state.LastError.Code = "subscription_sharing_usage_limit_exceeded"
	check(now, 100, true)
	check(now.Add(time.Hour), 99, true)
	state.LastError = nil
	state.Quota.ObserveResponseHeadersForProvider("codex", http.Header{"X-Codex-Primary-Used-Percent": {"23.5"}, "X-Codex-Primary-Window-Minutes": {"300"}}, now)
	check(now, 23.5, false)
}
