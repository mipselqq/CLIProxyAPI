package management

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	sdkauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestChatGPTLoginAndHub(t *testing.T) {
	fixture := setupSIWCFlow(t, false)
	fixture.router.POST("/chatgpt", fixture.h.StartChatGPTLogin)
	fixture.router.POST("/api-call", fixture.h.APICall)
	fixture.router.GET("/auth-files", fixture.h.ListAuthFiles)
	start := siwcRequest(t, fixture.router, http.MethodPost, "/chatgpt", nil)
	state := ojson.Get(start.Body.String(), "state").String()
	if start.Code != 200 || state == "" || ojson.Get(start.Body.String(), "flow").String() != "chatgpt" {
		t.Fatal("could not start standalone login")
	}
	bad := siwcRequest(t, fixture.router, http.MethodPost, "/callback", map[string]any{"code": "test", "state": state, "client_id": "dynamic_agent_client"})
	if bad.Code != 400 {
		t.Fatal("accepted unissued client ID")
	}
	siwcRequest(t, fixture.router, http.MethodDelete, "/session?state="+state, nil)
	fixture.h.tokenStore = sdkauth.NewFileTokenStore()
	account := &coreauth.Auth{ID: "chatgpt-test.json", FileName: "chatgpt-test.json", Provider: "codex", Metadata: map[string]any{
		"type": "codex", "login_method": "chatgpt", "email": "test@example.org", "use_siwc": true,
		"siwc": map[string]any{"access_token": "direct-secret", "refresh_token": "refresh-secret", "client_id": "oaiapp_test", "expires_at": time.Now().Add(time.Hour).Format(time.RFC3339)},
	}}
	if _, errSave := fixture.h.saveTokenRecord(t.Context(), account); errSave != nil {
		t.Fatal(errSave)
	}
	listing := siwcRequest(t, fixture.router, http.MethodGet, "/auth-files", nil).Body.String()
	if strings.Contains(listing, "-secret") || len(ojson.Get(listing, "files").Array()) != 2 {
		t.Fatal("unexpected hub account list")
	}
	entry := ojson.Get(listing, `files.#(email=="test@example.org")`)
	if entry.Get("provider").String() != "codex" || entry.Get("disabled").Bool() || entry.Get("auth_index").String() == "" {
		t.Fatal("ChatGPT account not visible in Codex hub")
	}
	for path, field := range map[string]string{"usage": "rate_limit.primary_window.used_percent", "rate-limit-reset-credits": "credits"} {
		result := siwcRequest(t, fixture.router, http.MethodPost, "/api-call", map[string]any{"method": "GET", "url": "https://chatgpt.com/backend-api/wham/" + path, "header": map[string]string{"Authorization": "Bearer $TOKEN$"}, "auth_index": entry.Get("auth_index").String()})
		body := ojson.Get(result.Body.String(), "body").String()
		if result.Code != 200 || !ojson.Get(body, field).Exists() || (path == "usage" && ojson.Get(body, field).Int() != 99) {
			t.Fatalf("unexpected %s response: %s", path, result.Body.String())
		}
	}
}
