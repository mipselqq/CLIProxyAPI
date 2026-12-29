package auth

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
)

const chatGPTQuotaExhaustedKey = "chatgpt_quota_exhausted"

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

func chatGPTQuotaCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "subscription_sharing_usage_limit_exceeded", "usage_limit_reached", "insufficient_quota", "quota_exceeded", "credit_balance_exhausted":
		return true
	}
	return false
}

func chatGPTQuotaError(failure *Error) bool {
	if failure == nil {
		return false
	}
	if chatGPTQuotaCode(failure.Code) {
		return true
	}
	for _, path := range []string{"error.code", "code", "response.error.code", "body.error.code", "error.type", "type"} {
		if chatGPTQuotaCode(ojson.Get(failure.Message, path).String()) {
			return true
		}
	}
	return false
}

func (auth *Auth) recordChatGPTQuota(result Result) {
	if result.SkipQuotaObservation || result.stateOnly || !IsChatGPTLogin(auth) {
		return
	}
	if result.Success {
		if result.CompletedResponse && auth.Metadata[chatGPTQuotaExhaustedKey] == true {
			auth.Metadata[chatGPTQuotaExhaustedKey] = false
		}
	} else if chatGPTQuotaError(result.Error) {
		auth.Metadata[chatGPTQuotaExhaustedKey] = true
	}
}

func (auth *Auth) ChatGPTUsage(now time.Time) ChatGPTUsage {
	plan, _ := auth.Metadata["plan_type"].(string)
	usage := ChatGPTUsage{Plan: plan, RateLimit: make(map[string]ChatGPTUsageWindow)}
	snapshot := auth.Quota
	exhausted, recorded := auth.Metadata[chatGPTQuotaExhaustedKey].(bool)
	if !recorded {
		exhausted = chatGPTQuotaError(auth.LastError)
	}
	for _, state := range auth.ModelStates {
		if state == nil {
			continue
		}
		if !recorded && !exhausted {
			exhausted = chatGPTQuotaError(state.LastError)
		}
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
