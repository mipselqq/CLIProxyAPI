package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/codex"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type ChatGPTLogin struct {
	URL, State      string
	client          *http.Client
	service         *codex.CodexAuth
	nonce, deviceID string
	pkce            *CodexPKCE
}

func NewChatGPTLogin(cfg *config.Config, client *http.Client) (*ChatGPTLogin, error) {
	settings := cfg.CloneForRuntime()
	if settings == nil {
		settings = &config.Config{}
	}
	settings.Codex.SignInWithChatGPTIdentifier = "T3 Code"
	if client == nil {
		client = util.SetProxy(&settings.SDKConfig, &http.Client{Timeout: 30 * time.Second})
	}
	deviceID := uuid.NewString()
	if settings.ServerID != "" {
		deviceID = uuid.NewHash(sha256.New(), uuid.NameSpaceURL, []byte(codex.SIWCResource+"/"+settings.ServerID), 8).String()
	}
	login := &ChatGPTLogin{client: client, service: NewCodexGrantClient(settings, "", client), deviceID: deviceID}
	var err error
	if login.pkce, err = codex.GenerateChatGPTPKCECodes(); err != nil {
		return nil, err
	}
	if login.State, err = codex.GenerateRandomBase64URL(); err != nil {
		return nil, err
	}
	if login.nonce, err = codex.GenerateRandomBase64URL(); err != nil {
		return nil, err
	}
	login.URL, err = login.service.GenerateSIWCAuthURL(login.State, login.nonce, login.deviceID, codex.SIWCRedirectURI, login.pkce)
	if err != nil {
		return nil, err
	}
	return login, nil
}

func (login *ChatGPTLogin) Exchange(ctx context.Context, state, code, clientID string) (*coreauth.Auth, error) {
	if state != login.State || !strings.HasPrefix(clientID, "oaiapp_") || len(clientID) <= len("oaiapp_") {
		return nil, errors.New("invalid ChatGPT registration callback")
	}
	grant, err := login.service.ExchangeSIWCCodeForTokens(ctx, code, clientID, codex.SIWCRedirectURI, login.deviceID, login.pkce)
	if err != nil {
		return nil, errors.New("ChatGPT token exchange failed")
	}
	const issuer = "https://auth.openai.com"
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, login.client), issuer+"/.well-known/jwks.json")
	verifier := oidc.NewVerifier(issuer, keys, &oidc.Config{ClientID: clientID, SupportedSigningAlgs: []string{oidc.RS256, oidc.ES256}})
	identity, errVerify := verifier.Verify(ctx, grant.IDToken)
	if errVerify != nil || identity.Nonce != login.nonce || identity.Subject == "" {
		return nil, errors.New("invalid ChatGPT identity")
	}
	var claims struct {
		Email string `json:"email"`
		Auth  struct {
			Plan      string `json:"chatgpt_plan_type"`
			AccountID string `json:"chatgpt_account_id"`
		} `json:"https://api.openai.com/auth"`
	}
	if errClaims := identity.Claims(&claims); errClaims != nil {
		return nil, errors.New("invalid ChatGPT account claims")
	}
	key := sha256.Sum256([]byte(identity.Subject + "\x00" + claims.Auth.AccountID))
	name := fmt.Sprintf("chatgpt-%x.json", key[:16])
	metadata := map[string]any{
		"type": "codex", "auth_kind": "oauth", "login_method": "chatgpt",
		"email": strings.TrimSpace(claims.Email), "use_siwc": true, "siwc": grant.ToMap(),
	}
	if claims.Auth.Plan != "" {
		metadata["plan_type"] = claims.Auth.Plan
	}
	if claims.Auth.AccountID != "" {
		metadata["account_id"] = claims.Auth.AccountID
	}
	return &coreauth.Auth{ID: name, FileName: name, Provider: "codex", Metadata: metadata, Status: coreauth.StatusActive}, nil
}
