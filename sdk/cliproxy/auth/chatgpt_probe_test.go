package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestChatGPTQuotaProbe(t *testing.T) {
	for _, test := range []struct {
		name    string
		failure error
	}{
		{"recovered", nil},
		{"unavailable", errors.New("connection failed")},
		{"still_empty", customStatusError{code: 429, msg: `{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}`}},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Now()
			first := now.Add(-chatGPTQuotaInterval)
			manager := NewManager(nil, nil, nil)
			upstream := &issue7737VerifyExecutor{id: "codex"}
			if test.failure != nil {
				upstream.onStream = func(context.Context, *Auth, executor.Request, executor.Options) (*executor.StreamResult, error) {
					return nil, test.failure
				}
			}
			manager.RegisterExecutor(upstream)
			account, err := manager.Register(t.Context(), &Auth{ID: "scheduled-chatgpt", Provider: "codex", Status: StatusActive, Metadata: map[string]any{
				"login_method": "chatgpt", "use_siwc": true, "siwc": map[string]any{"access_token": "test"},
				chatGPTQuotaExhaustedKey: true, chatGPTQuotaFirstKey: first.UTC().Format(time.RFC3339Nano), chatGPTQuotaModelKey: "gpt-test",
			}})
			if err != nil {
				t.Fatal(err)
			}
			before := now.Add(-time.Minute)
			loop := newAuthAutoRefreshLoop(manager, time.Minute, 1)
			loop.rebuild(before)
			if next, ok := loop.peek(); !ok || !next.Equal(now) {
				t.Fatalf("scheduled %v, want %v", next, now)
			}
			if blocked, reason, until := isAuthBlockedForModel(account, "gpt-test", before); !blocked || reason != blockReasonCooldown || !until.Equal(now) {
				t.Fatal("account was not excluded until the scheduled check")
			}
			manager.probeChatGPTQuota(t.Context(), account.ID, account.RegistrationEpoch, before)
			if upstream.streamCalls.Load() != 0 {
				t.Fatal("probe ran early")
			}
			loop.handleDue(t.Context(), now)
			if len(loop.jobs) != 1 {
				t.Fatal("missing probe job")
			}
			manager.refreshLoop = loop
			go loop.worker(t.Context())
			timeout := time.After(5 * time.Second)
			for {
				select {
				case <-loop.wakeCh:
				case <-timeout:
					t.Fatal("quota probe did not finish")
				}
				manager.mu.RLock()
				done := manager.refreshJobs[account.ID] == nil
				manager.mu.RUnlock()
				if done {
					break
				}
			}
			current, _ := manager.GetByID(account.ID)
			manager.probeChatGPTQuota(t.Context(), current.ID, current.RegistrationEpoch, now)
			if upstream.streamCalls.Load() != 1 || upstream.lastModel != "gpt-test" || upstream.lastStreamAuth.ID != account.ID {
				t.Fatal("unexpected verify dispatch")
			}
			retry := current.chatGPTQuotaRetryAt()
			if test.failure == nil {
				if !retry.IsZero() || current.Metadata[chatGPTQuotaExhaustedKey] != false {
					t.Fatal("did not clear exhausted account")
				}
			} else if retry.Before(now.Add(chatGPTQuotaInterval)) || current.Metadata[chatGPTQuotaFirstKey] != account.Metadata[chatGPTQuotaFirstKey] {
				t.Fatalf("failed verification lost the first error or retry deadline: %v", retry)
			}
		})
	}
}
