package auth_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	sdkauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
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
	check(now.Add(time.Hour), 100, true)
	state.LastError = nil
	state.Quota.ObserveResponseHeadersForProvider("codex", http.Header{"X-Codex-Primary-Used-Percent": {"23.5"}, "X-Codex-Primary-Window-Minutes": {"300"}}, now)
	check(now, 23.5, false)
}

func TestChatGPTQuotaFollowsCompletedGeneration(t *testing.T) {
	store := sdkauth.NewFileTokenStore()
	store.SetBaseDir(t.TempDir())
	manager := auth.NewManager(store, nil, nil)
	account := &auth.Auth{ID: "chatgpt-test.json", FileName: "chatgpt-test.json", Provider: "codex", Metadata: map[string]any{
		"type": "codex", "login_method": "chatgpt", "use_siwc": true,
		"siwc": map[string]any{"access_token": "test", "refresh_token": "test"},
	}}
	if _, err := manager.Register(t.Context(), account); err != nil {
		t.Fatal(err)
	}
	check := func(expected float64) {
		t.Helper()
		current, ok := manager.GetByID(account.ID)
		if !ok {
			t.Fatal("missing ChatGPT account")
		}
		for _, at := range []time.Time{time.Now(), time.Now().Add(24 * time.Hour)} {
			usage := current.ChatGPTUsage(at)
			if used := usage.RateLimit["primary_window"].UsedPercent; used != expected {
				t.Fatalf("used at %v = %v, want %v", at, used, expected)
			}
		}
	}
	reload := func() {
		t.Helper()
		manager = auth.NewManager(store, nil, nil)
		if err := manager.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	failure := auth.Result{AuthID: account.ID, Provider: "codex", Model: "gpt-6.3-astra", CredentialScope: true,
		Error: &auth.Error{Code: "force_cooldown", HTTPStatus: 429, Message: `{"error":{"code":"rate_limit_exceeded","message":"subscription_sharing_usage_limit_exceeded"}}`}}
	manager.MarkResult(t.Context(), failure)
	check(99)
	message := auth.SanitizeRenewalMessage(`{"error":{"type":"invalid_request_error","code":"subscription_sharing_usage_limit_exceeded","param":null},"sequence_number":3,"extra":{"code":"private-oauth-code"}}`)
	if strings.Contains(message, "private-oauth-code") {
		t.Fatal("leaked an OAuth code")
	}
	failure.Error = &auth.Error{Code: "force_cooldown", HTTPStatus: 429, Message: message}
	manager.MarkResult(t.Context(), failure)
	check(100)
	initial, _ := manager.GetByID(account.ID)
	first, err := time.Parse(time.RFC3339Nano, initial.Metadata["chatgpt_quota_exhausted_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	wantRetry := first.Add(5*time.Hour + time.Minute)
	if !initial.Quota.NextRecoverAt.Equal(wantRetry) {
		t.Fatalf("cooldown = %s, want %s", initial.Quota.NextRecoverAt, wantRetry)
	}
	manager.MarkResult(t.Context(), failure)
	reload()
	check(100)
	reloaded, _ := manager.GetByID(account.ID)
	window := reloaded.ChatGPTUsage(time.Now()).RateLimit["primary_window"]
	if reloaded.Metadata["chatgpt_quota_exhausted_at"] != initial.Metadata["chatgpt_quota_exhausted_at"] || window.ResetAt != wantRetry.Add(time.Second-time.Nanosecond).Unix() {
		t.Fatalf("repeated quota failure changed first deadline: %v", window)
	}
	failure.Error = &auth.Error{Code: "server_error", HTTPStatus: 503}
	manager.MarkResult(t.Context(), failure)
	check(100)
	success := auth.Result{AuthID: account.ID, Provider: "codex", Model: "gpt-6-luna", Success: true}
	manager.MarkResult(t.Context(), success)
	check(100)
	success.CompletedResponse = true
	success.SkipQuotaObservation = true
	manager.MarkResult(t.Context(), success)
	check(100)
	success.SkipQuotaObservation = false
	manager.MarkResult(t.Context(), success)
	check(99)
	reload()
	check(99)
	recovered, _ := manager.GetByID(account.ID)
	if recovered.Metadata["chatgpt_quota_exhausted_at"] != nil || recovered.Metadata["chatgpt_quota_retry_at"] != nil {
		t.Fatal("successful generation did not clear retry state")
	}
}
