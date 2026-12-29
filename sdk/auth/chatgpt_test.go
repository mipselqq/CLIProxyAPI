package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/json"
	"github.com/go-jose/go-jose/v4"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/codex"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestChatGPTLoginDirectGrant(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const clientID = "oaiapp_test"
	var query url.Values
	var nonce string
	client := &http.Client{Transport: browserGrantTransport(func(req *http.Request) (*http.Response, error) {
		var response any
		switch req.URL.String() {
		case codex.SIWCTokenURL:
			if len(req.FormValue("code_verifier")) != 86 {
				t.Fatal("expected 64 bytes of PKCE entropy")
			}
			challenge := sha256.Sum256([]byte(req.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(challenge[:]) != query.Get("code_challenge") || req.FormValue("client_id") != clientID || req.FormValue("resource") != codex.SIWCResource || req.FormValue("redirect_uri") != codex.SIWCRedirectURI {
				t.Fatal("invalid direct exchange")
			}
			claims, errMarshal := json.Marshal(map[string]any{"sub": "subject", "email": "test@example.org", "nonce": nonce, "aud": clientID, "iss": "https://auth.openai.com", "exp": time.Now().Add(time.Hour).Unix()})
			if errMarshal != nil {
				t.Fatal(errMarshal)
			}
			signed, errSign := signer.Sign(claims)
			if errSign != nil {
				t.Fatal(errSign)
			}
			token, errToken := signed.CompactSerialize()
			if errToken != nil {
				t.Fatal(errToken)
			}
			response = map[string]any{"access_token": "direct", "refresh_token": "refresh", "id_token": token, "expires_in": 3600, "scope": codex.SIWCScope}
		case "https://auth.openai.com/.well-known/jwks.json":
			response = jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey}}}
		default:
			t.Errorf("unexpected endpoint %s", req.URL.Path)
		}
		body, errBody := json.Marshal(response)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, errBody
	})}
	login, errLogin := NewChatGPTLogin(nil, client)
	if errLogin != nil {
		t.Fatal(errLogin)
	}
	parsed, errParse := url.Parse(login.URL)
	if errParse != nil {
		t.Fatal(errParse)
	}
	query = parsed.Query()
	if query.Get("agent_name_hint") != codex.SIWCAgentNameHint || query.Get("client_id") != "dynamic_agent_client" || query.Get("scope") != codex.SIWCScope || query.Get("nonce") == "" || !strings.HasPrefix(query.Get("ext_agent_host_id"), "urn:uuid:") {
		t.Fatal("invalid registration parameters")
	}
	if _, errState := login.Exchange(t.Context(), "wrong", "code", clientID); errState == nil {
		t.Fatal("accepted wrong state")
	}
	if _, errNonce := login.Exchange(t.Context(), login.State, "code", clientID); errNonce == nil {
		t.Fatal("accepted wrong nonce")
	}
	nonce = query.Get("nonce")
	record, errExchange := login.Exchange(t.Context(), login.State, "code", clientID)
	if errExchange != nil {
		t.Fatal(errExchange)
	}
	store := NewFileTokenStore()
	store.SetBaseDir(t.TempDir())
	if _, errSave := store.Save(coreauth.WithAuthCreationIntent(t.Context()), record); errSave != nil {
		t.Fatal(errSave)
	}
	loaded, errList := store.List(t.Context())
	if errList != nil || len(loaded) != 1 {
		t.Fatalf("reload: %d credentials, %v", len(loaded), errList)
	}
	account := loaded[0]
	headers := http.Header{"User-Agent": {"codex_cli_rs/1.0"}}
	if account.Provider != "codex" || account.Metadata["email"] != "test@example.org" || account.Metadata["access_token"] != nil || !coreauth.IsCodexUseSIWCForRequest(t.Context(), account, headers) || account.CodexSIWCStatus(time.Now()) != coreauth.SIWCStatusValid {
		t.Fatal("direct account not usable by Codex after reload")
	}
	if account.SessionTokenExpiry().ForRequest(t.Context(), headers).IsZero() {
		t.Fatal("missing direct expiry for Codex client")
	}
}
