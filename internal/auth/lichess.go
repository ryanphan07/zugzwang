package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"

	"golang.org/x/oauth2"
)

const (
	// clientID is any string that names the app: Lichess has no app registration.
	clientID = "zugzwang"
	// scope is the smallest one Lichess documents for /api/stream/event, which
	// Z3-S2 reads; /api/account and the rated-game export need none (D79).
	scope = "challenge:read"
	// CallbackPath is where Lichess sends the player back to.
	CallbackPath = "/auth/callback"
)

// Lichess makes the sign-in calls. Its HTTP client must be a sources.Client's,
// so these calls obey D2's one request at a time and 429 rules.
type Lichess struct {
	base string
	http *http.Client
	conf oauth2.Config
}

// NewLichess takes Lichess's root URL and the site's own (ZZ_BASE_URL).
func NewLichess(lichessURL, siteURL string, transport http.RoundTripper) *Lichess {
	return &Lichess{
		base: lichessURL,
		http: &http.Client{Transport: transport},
		conf: oauth2.Config{
			ClientID:    clientID,
			RedirectURL: siteURL + CallbackPath,
			Scopes:      []string{scope},
			Endpoint: oauth2.Endpoint{
				AuthURL:   lichessURL + "/oauth",
				TokenURL:  lichessURL + "/api/token",
				AuthStyle: oauth2.AuthStyleInParams, // client_id in the form; there is no secret
			},
		},
	}
}

// Begin returns a fresh state and PKCE verifier and the Lichess page to send the
// player to. Only the verifier's SHA-256 is in the URL; Lichess checks it against
// the verifier that Exchange sends, so a stolen code is useless on its own.
func (l *Lichess) Begin() (state, verifier, url string) {
	state, verifier = oauth2.GenerateVerifier(), oauth2.GenerateVerifier() // 32 random bytes each
	return state, verifier, l.conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
}

// ErrBusy means Lichess answered 429, or the wait for this server's one request
// slot ran out (an import holds it while it downloads).
var ErrBusy = errors.New("lichess is busy")

// Exchange trades the authorization code for an access token. Its errors carry a
// status or OAuth error code only, never the response body.
func (l *Lichess) Exchange(ctx context.Context, code, verifier string) (string, error) {
	tok, err := l.conf.Exchange(context.WithValue(ctx, oauth2.HTTPClient, l.http), code, oauth2.VerifierOption(verifier))
	if err == nil {
		return tok.AccessToken, nil
	}
	var re *oauth2.RetrieveError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "", fmt.Errorf("token exchange: %w", ErrBusy)
	case errors.As(err, &re) && re.Response != nil && re.Response.StatusCode == http.StatusTooManyRequests:
		return "", fmt.Errorf("token exchange: %w", ErrBusy)
	case errors.As(err, &re) && re.Response != nil:
		return "", fmt.Errorf("token exchange: status %d", re.Response.StatusCode)
	}
	return "", errors.New("token exchange: no usable response")
}

// accountID is the form of a Lichess account ID: the lowercase username.
var accountID = regexp.MustCompile(`^[a-z0-9_-]{2,30}$`)

// AccountID returns the Lichess ID of the token's owner.
func (l *Lichess) AccountID(ctx context.Context, token string) (string, error) {
	resp, err := l.call(ctx, http.MethodGet, "/api/account", token)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", statusError("account", resp.StatusCode)
	}
	var account struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&account); err != nil || !accountID.MatchString(account.ID) {
		return "", errors.New("account: unexpected response")
	}
	return account.ID, nil
}

// Revoke ends the token at Lichess. A 401 means it was already dead, which is
// what the caller wanted.
func (l *Lichess) Revoke(ctx context.Context, token string) error {
	resp, err := l.call(ctx, http.MethodDelete, "/api/token", token)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusUnauthorized {
		return statusError("revoke", resp.StatusCode)
	}
	return nil
}

func (l *Lichess) call(ctx context.Context, method, path, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, l.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := l.http.Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrBusy
	}
	return resp, err // http.Client's errors name the method and URL, never a header
}

func statusError(what string, code int) error {
	if code == http.StatusTooManyRequests {
		return fmt.Errorf("%s: %w", what, ErrBusy)
	}
	return fmt.Errorf("%s: status %d", what, code)
}
