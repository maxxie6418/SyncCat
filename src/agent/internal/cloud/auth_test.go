package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type cloudTokenRoundTrip func(*http.Request) (*http.Response, error)

func (f cloudTokenRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func cloudTokenReply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestCloudOAuthFlow(t *testing.T) {
	for _, kind := range []string{"drive", "dropbox"} {
		t.Run(kind, func(t *testing.T) {
			account := Account{Kind: kind, ClientID: "test-app", ClientSecret: "secret-app"}
			p, err := oauthProvider(account)
			if err != nil {
				t.Fatal(err)
			}
			oldBrowser, oldClient := browserLaunch, tokenClient
			t.Cleanup(func() { browserLaunch, tokenClient = oldBrowser, oldClient })
			var challenge, callback string
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			browserLaunch = func(link string) error {
				u, err := url.Parse(link)
				if err != nil || !strings.HasPrefix(link, p.login+"?") || strings.Contains(link, account.ClientSecret) {
					t.Fatal("invalid browser URL or exposed secret")
				}
				q := u.Query()
				challenge = q.Get("code_challenge")
				callback = q.Get("redirect_uri")
				if !strings.HasPrefix(callback, "http://127.0.0.1:") || q.Get("client_id") != account.ClientID || q.Get("scope") != p.scope ||
					q.Get("code_challenge_method") != "S256" || len(challenge) != 43 || q.Get("state") == "" {
					t.Fatal("incorrect PKCE request")
				}
				if kind == "dropbox" && (callback != "http://127.0.0.1:53682/" || q.Get("token_access_type") != "offline") ||
					kind == "drive" && q.Get("access_type") != "offline" {
					t.Fatal("missing offline access")
				}
				for _, state := range []string{"stale", q.Get("state")} {
					req, err := http.NewRequestWithContext(ctx, "GET", callback+"?code=private&state="+state, nil)
					if err != nil {
						return err
					}
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						return err
					}
					data, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					if (state == "stale") != (resp.StatusCode == http.StatusNotFound) || strings.Contains(string(data), "private") {
						t.Fatal("incorrect callback state or reflected code")
					}
				}
				return nil
			}
			requests := 0
			tokenClient = &http.Client{Transport: cloudTokenRoundTrip(func(req *http.Request) (*http.Response, error) {
				requests++
				if req.URL.String() != p.token || req.Method != http.MethodPost || req.ParseForm() != nil || req.Form.Get("client_id") != account.ClientID {
					t.Fatal("bad token endpoint")
				}
				if kind == "drive" && req.Form.Get("client_secret") != account.ClientSecret {
					t.Fatal("client secret missing")
				}
				if requests == 1 {
					digest := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
					if challenge != base64.RawURLEncoding.EncodeToString(digest[:]) || req.Form.Get("code") != "private" ||
						req.Form.Get("redirect_uri") != callback || req.Form.Get("grant_type") != "authorization_code" {
						t.Fatal("bad code exchange")
					}
					return cloudTokenReply(200, `{"access_token":"first","expires_in":3600,"refresh_token":"renew"}`), nil
				}
				if req.Form.Get("grant_type") != "refresh_token" || req.Form.Get("refresh_token") != "renew" {
					t.Fatal("wrong refresh request")
				}
				return cloudTokenReply(200, `{"access_token":"second","expires_in":3600}`), nil
			})}
			account.Token, err = authorize(ctx, account)
			if err != nil {
				t.Fatal(err)
			}
			if same, err := refresh(ctx, account); err != nil || same != account || requests != 1 {
				t.Fatal("unnecessary refresh")
			}
			var token oauthToken
			if json.Unmarshal([]byte(account.Token), &token) != nil || token.Access != "first" {
				t.Fatal("missing token")
			}
			token.Expiry = time.Now().Add(-time.Minute)
			data, _ := json.Marshal(token)
			account.Token = string(data)
			updated, err := refresh(ctx, account)
			if err != nil || json.Unmarshal([]byte(updated.Token), &token) != nil || token.Access != "second" || token.Refresh != "renew" {
				t.Fatal("failed token refresh")
			}
		})
	}
}

func TestCloudOAuthFailsClosed(t *testing.T) {
	oldBrowser, oldClient := browserLaunch, tokenClient
	t.Cleanup(func() { browserLaunch, tokenClient = oldBrowser, oldClient })
	account := Account{Kind: "drive", ClientID: "client", ClientSecret: "secret", Token: `{"refresh_token":"refresh"}`}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	browserLaunch = func(link string) error {
		u, _ := url.Parse(link)
		q := u.Query()
		resp, err := http.Get(q.Get("redirect_uri") + "?error=access_denied&state=" + q.Get("state"))
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if _, err := authorize(ctx, account); !errors.Is(err, errCloudAuth) {
		t.Fatal("denied authorization accepted")
	}
	p, _ := oauthProvider(account)
	for _, test := range []struct {
		status   int
		response string
		want     error
	}{
		{400, `{"error":"invalid_grant","error_description":"secret"}`, errCloudAuth},
		{200, `{"access_token":"value","expires_in":1200,"scope":"https://www.googleapis.com/auth/drive.file"}`, errDriveScope},
		{200, `{"access_token":"value","expires_in":1200}`, errCloudAuth},
		{302, "", errCloudAuth},
	} {
		tokenClient = &http.Client{Transport: cloudTokenRoundTrip(func(*http.Request) (*http.Response, error) {
			return cloudTokenReply(test.status, test.response), nil
		})}
		if _, err := exchangeToken(ctx, account, p, url.Values{"grant_type": {"authorization_code"}}); !errors.Is(err, test.want) {
			t.Fatal(err)
		}
	}
	dropbox := Account{Kind: "dropbox", ClientID: "test", ClientSecret: "test"}
	p, _ = oauthProvider(dropbox)
	tokenClient = &http.Client{Transport: cloudTokenRoundTrip(func(*http.Request) (*http.Response, error) {
		return cloudTokenReply(200, `{"access_token":"value","expires_in":1200,"scope":"account_info.read files.content.read"}`), nil
	})}
	if _, err := exchangeToken(ctx, dropbox, p, url.Values{}); !errors.Is(err, errDropboxScope) {
		t.Fatal(err)
	}
	cancel()
	if _, err := authorize(ctx, account); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled authorization started")
	}
}
