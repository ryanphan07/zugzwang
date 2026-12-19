package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

const (
	sessionCookie = "zz_session"
	loginCookie   = "zz_login"
	// SessionLife is how long a sign-in lasts (D79).
	SessionLife = 30 * 24 * time.Hour
	loginLife   = 10 * time.Minute
	loginPath   = "/auth/"
)

// Cookies reads and writes the two cookies. Both are HttpOnly (no script can
// read them) and SameSite=Lax (another site's form post does not carry them,
// but the redirect back from Lichess does).
type Cookies struct {
	Sealer *Sealer
	Secure bool // true when ZZ_BASE_URL is https
	Now    func() time.Time
}

func (c *Cookies) set(w http.ResponseWriter, name, value, path string, life time.Duration) {
	ck := &http.Cookie{Name: name, Value: value, Path: path, HttpOnly: true, Secure: c.Secure, SameSite: http.SameSiteLaxMode, MaxAge: int(life.Seconds())}
	if life <= 0 {
		ck.MaxAge = -1 // delete it
	}
	http.SetCookie(w, ck)
}

// StartSession gives the browser a random 32-byte session ID and returns what
// the database stores for it.
func (c *Cookies) StartSession(w http.ResponseWriter) (hash []byte, expires time.Time) {
	id := make([]byte, 32)
	rand.Read(id)
	c.set(w, sessionCookie, base64.RawURLEncoding.EncodeToString(id), "/", SessionLife)
	return hashID(id), c.Now().Add(SessionLife)
}

// Session returns the stored form of the request's session ID, or nil. Only the
// hash is stored, so a copy of the database opens nobody's session. The ID has
// 256 random bits, so a plain sha256 needs no salt.
func (c *Cookies) Session(r *http.Request) []byte {
	ck, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	id, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil || len(id) != 32 {
		return nil
	}
	return hashID(id)
}

// EndSession removes the session cookie.
func (c *Cookies) EndSession(w http.ResponseWriter) { c.set(w, sessionCookie, "", "/", 0) }

func hashID(id []byte) []byte {
	sum := sha256.Sum256(id)
	return sum[:]
}

// login is what must survive the trip to Lichess and back.
type login struct {
	State    string    `json:"s"`
	Verifier string    `json:"v"`
	Expires  time.Time `json:"e"`
}

// StartLogin stores the state and PKCE verifier in a sealed cookie for ten
// minutes, so a sign-in can be finished only by the browser that started it.
func (c *Cookies) StartLogin(w http.ResponseWriter, state, verifier string) error {
	plain, err := json.Marshal(login{state, verifier, c.Now().Add(loginLife)})
	if err != nil {
		return err
	}
	c.set(w, loginCookie, base64.RawURLEncoding.EncodeToString(c.Sealer.Seal(plain, loginCookie)), loginPath, loginLife)
	return nil
}

// ErrState means the callback does not belong to a sign-in this browser started
// in the last ten minutes.
var ErrState = errors.New("the sign-in state is missing, expired or does not match")

// FinishLogin removes the login cookie and returns its verifier if state is the
// one it holds.
func (c *Cookies) FinishLogin(w http.ResponseWriter, r *http.Request, state string) (verifier string, err error) {
	c.set(w, loginCookie, "", loginPath, 0) // one use, whatever happens next
	ck, err := r.Cookie(loginCookie)
	if err != nil {
		return "", ErrState
	}
	sealed, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil {
		return "", ErrState
	}
	plain, err := c.Sealer.Open(sealed, loginCookie)
	if err != nil {
		return "", ErrState
	}
	var l login
	if json.Unmarshal(plain, &l) != nil || l.State == "" || !c.Now().Before(l.Expires) ||
		subtle.ConstantTimeCompare([]byte(l.State), []byte(state)) != 1 {
		return "", ErrState
	}
	return l.Verifier, nil
}
