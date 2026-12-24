package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const CookieName = "vantage_session"

type Jar struct {
	mu     sync.RWMutex
	secret []byte
	// persist stores a new secret so that a rotation survives a restart.
	persist func([]byte) error
	ttl     time.Duration
	secure  bool
}

type payload struct {
	User string `json:"u"`
	Exp  int64  `json:"e"`
}

func NewJar(secret []byte, ttl time.Duration, secure bool) *Jar {
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
	}
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	return &Jar{secret: secret, ttl: ttl, secure: secure}
}

// OnRotate sets where Rotate saves the new signing secret.
func (j *Jar) OnRotate(persist func([]byte) error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.persist = persist
}

// Rotate replaces the signing secret, which ends every session issued so far.
func (j *Jar) Rotate() error {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.persist != nil {
		if err := j.persist(secret); err != nil {
			return err
		}
	}
	j.secret = secret
	return nil
}

func (j *Jar) sign(raw []byte) []byte {
	j.mu.RLock()
	defer j.mu.RUnlock()
	mac := hmac.New(sha256.New, j.secret)
	mac.Write(raw)
	return mac.Sum(nil)
}

func (j *Jar) mint(user string) (string, error) {
	p := payload{User: user, Exp: time.Now().Add(j.ttl).Unix()}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	tok := base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(j.sign(raw))
	return tok, nil
}

func (j *Jar) Issue(w http.ResponseWriter, user string) (string, error) {
	tok, err := j.mint(user)
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   j.secure,
		MaxAge:   int(j.ttl.Seconds()),
	})
	return tok, nil
}

func (j *Jar) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
	})
}

func (j *Jar) Parse(tok string) (string, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return "", errors.New("bad session")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", err
	}
	sum, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	if !hmac.Equal(j.sign(raw), sum) {
		return "", errors.New("bad session")
	}
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", err
	}
	if time.Now().Unix() > p.Exp {
		return "", errors.New("expired")
	}
	return p.User, nil
}

func (j *Jar) User(r *http.Request) (string, error) {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return "", err
	}
	return j.Parse(c.Value)
}

func RandomSecret() []byte {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b
}
