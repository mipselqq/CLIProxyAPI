package auth

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ChatGPTUsageWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAt            int64   `json:"reset_at,omitempty"`
}

type ChatGPTUsage struct {
	Plan      string                        `json:"plan_type,omitempty"`
	RateLimit map[string]ChatGPTUsageWindow `json:"rate_limit"`
	Estimated bool                          `json:"estimated,omitempty"`
}

func chatGPTQuotaReached(quota QuotaState, last *Error, retry time.Time, now time.Time) bool {
	if !quota.NextRecoverAt.IsZero() {
		retry = quota.NextRecoverAt
	}
	if !retry.IsZero() && !retry.After(now) {
		return false
	}
	if last == nil {
		return quota.Exceeded
	}
	if isTransientRateLimitResultError(last) {
		return false
	}
	if quota.Exceeded && quota.Reason == "credential_quota" {
		return true
	}
	message := strings.ToLower(last.Code + " " + last.Message)
	for _, marker := range []string{"subscription_sharing_usage_limit_exceeded", "usage_limit_reached", "insufficient_quota", "quota_exceeded", "credit_balance_exhausted", "usage limit has been reached"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func (auth *Auth) ChatGPTUsage(now time.Time) ChatGPTUsage {
	plan, _ := auth.Metadata["plan_type"].(string)
	usage := ChatGPTUsage{Plan: plan, RateLimit: make(map[string]ChatGPTUsageWindow)}
	snapshot := auth.Quota
	exhausted := chatGPTQuotaReached(auth.Quota, auth.LastError, auth.NextRetryAfter, now)
	for _, state := range auth.ModelStates {
		if state == nil {
			continue
		}
		exhausted = exhausted || chatGPTQuotaReached(state.Quota, state.LastError, state.NextRetryAfter, now)
		if state.Quota.ObservedAt.After(snapshot.ObservedAt) {
			snapshot = state.Quota
		}
	}
	if !exhausted {
		for _, key := range []string{"primary", "secondary"} {
			prefix := "X-Codex-" + http.CanonicalHeaderKey(key) + "-"
			percent, err := strconv.ParseFloat(snapshot.Signals[prefix+"Used-Percent"], 64)
			minutes, _ := strconv.ParseInt(snapshot.Signals[prefix+"Window-Minutes"], 10, 32)
			reset, _ := strconv.ParseInt(snapshot.Signals[prefix+"Reset-At"], 10, 64)
			if err != nil || math.IsNaN(percent) || percent < 0 || percent > 100 || minutes <= 0 || (reset != 0 && reset <= now.Unix()) {
				continue
			}
			usage.RateLimit[key+"_window"] = ChatGPTUsageWindow{UsedPercent: percent, LimitWindowSeconds: minutes * 60, ResetAt: reset}
		}
	}
	if len(usage.RateLimit) == 0 {
		usage.Estimated = true
		window := ChatGPTUsageWindow{UsedPercent: 99, LimitWindowSeconds: 7 * 24 * 3600}
		if exhausted {
			window.UsedPercent = 100
		}
		usage.RateLimit["primary_window"] = window
	}
	return usage
}
