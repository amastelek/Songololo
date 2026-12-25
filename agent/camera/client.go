package camera

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/camera"
)

const (
	dialTimeout    = 4 * time.Second
	requestTimeout = 10 * time.Second
	maxBody        = 4 << 20
)

var (
	errRefused = errors.New("login refused")
	errOffline = errors.New("no answer on HTTP or HTTPS")
	errBasic   = errors.New("it only offers Basic authentication, which would send the password readable; switch it to Digest")
)

type lockedError struct{ seconds int }

func (e lockedError) Error() string {
	if e.seconds > 0 {
		return fmt.Sprintf("the camera locked this login after wrong passwords, for another %d min", (e.seconds+59)/60)
	}
	return "the camera locked this login after wrong passwords"
}

type statusError struct {
	code int
	body string
}

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

// client talks to one camera. The password only ever leaves as a digest.
type client struct {
	http      *http.Client
	base      string // "http://10.0.0.5"
	login     ent.Login
	challenge map[string]string
	nc        int
	loggedIn  bool
}

func newClient() *client {
	return &client{http: &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			Proxy:       nil, // cameras are on the local network
			DialContext: (&net.Dialer{Timeout: dialTimeout}).DialContext,
			// cameras have self-signed certificates, and old ones old ciphers
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, CipherSuites: allCiphers()},
			TLSHandshakeTimeout: 6 * time.Second,
			MaxIdleConnsPerHost: 1,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func allCiphers() []uint16 {
	var ids []uint16
	for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		ids = append(ids, s.ID)
	}
	return ids
}

func (c *client) close() { c.http.CloseIdleConnections() }

func hostURL(scheme, host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		if _, _, err := net.SplitHostPort(host); err != nil {
			host = "[" + host + "]" // IPv6
		}
	}
	return scheme + "://" + host
}

func (c *client) do(ctx context.Context, path, authorization string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, nil, err
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	return res, body, err
}

// open finds out whether the camera answers on HTTP or HTTPS, and gets its challenge.
func (c *client) open(ctx context.Context, host, path string) error {
	for _, scheme := range []string{"http", "https"} {
		c.base = hostURL(scheme, host)
		res, body, err := c.do(ctx, path, "")
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 && scheme == "http" {
			// only to the same camera: the login isn't for anything else
			if u, err := res.Location(); err == nil && u.Scheme == "https" && u.Hostname() == mustHost(c.base) {
				c.base = hostURL("https", u.Host)
				if res, body, err = c.do(ctx, path, ""); err != nil {
					return errOffline
				}
			}
		}
		if e := lockState(body); e != nil {
			return e
		}
		switch res.StatusCode {
		case http.StatusUnauthorized:
			return c.setChallenge(res)
		case http.StatusOK:
			return nil // no login needed
		}
		return statusError{res.StatusCode, string(body)}
	}
	return errOffline
}

func mustHost(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

var reParam = regexp.MustCompile(`([a-zA-Z0-9_-]+)\s*=\s*(?:"([^"]*)"|([^\s,]+))`)

// setChallenge takes the strongest digest that is offered.
func (c *client) setChallenge(res *http.Response) error {
	var best map[string]string
	basic := false
	for _, h := range res.Header.Values("WWW-Authenticate") {
		scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
		if strings.EqualFold(scheme, "Basic") {
			basic = true
			// some send both in one header
			i := strings.Index(strings.ToLower(rest), "digest ")
			if i < 0 {
				continue
			}
			scheme, rest = "Digest", rest[i+len("digest "):]
		}
		if !strings.EqualFold(scheme, "Digest") {
			continue
		}
		p := map[string]string{}
		for _, m := range reParam.FindAllStringSubmatch(rest, -1) {
			p[strings.ToLower(m[1])] = m[2] + m[3]
		}
		if p["nonce"] == "" || newHash(p["algorithm"]) == nil {
			continue
		}
		if best == nil || strings.HasPrefix(strings.ToUpper(p["algorithm"]), "SHA-256") {
			best = p
		}
	}
	if best == nil {
		if basic {
			return errBasic
		}
		return errors.New("it asks for a login in a way that isn't supported")
	}
	c.challenge, c.nc = best, 0
	return nil
}

func newHash(algorithm string) func() hash.Hash {
	switch strings.TrimSuffix(strings.ToUpper(algorithm), "-SESS") {
	case "", "MD5":
		return md5.New
	case "SHA-256":
		return sha256.New
	}
	return nil
}

func (c *client) authorization(uri string) string {
	p := c.challenge
	newH := newHash(p["algorithm"])
	h := func(s string) string {
		x := newH()
		x.Write([]byte(s))
		return hex.EncodeToString(x.Sum(nil))
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	cnonce := hex.EncodeToString(b)
	c.nc++
	nc := fmt.Sprintf("%08x", c.nc)

	ha1 := h(c.login.Username + ":" + p["realm"] + ":" + c.login.Password)
	if strings.HasSuffix(strings.ToUpper(p["algorithm"]), "-SESS") {
		ha1 = h(ha1 + ":" + p["nonce"] + ":" + cnonce)
	}
	ha2 := h("GET:" + uri)
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	out := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`, quote.Replace(c.login.Username), p["realm"], p["nonce"], uri)
	qop := false
	for _, q := range strings.Split(p["qop"], ",") {
		qop = qop || strings.TrimSpace(q) == "auth"
	}
	if qop {
		out += fmt.Sprintf(`, response="%s", qop=auth, nc=%s, cnonce="%s"`, h(strings.Join([]string{ha1, p["nonce"], nc, cnonce, "auth", ha2}, ":")), nc, cnonce)
	} else {
		out += fmt.Sprintf(`, response="%s"`, h(ha1+":"+p["nonce"]+":"+ha2))
		if strings.HasSuffix(strings.ToUpper(p["algorithm"]), "-SESS") {
			out += fmt.Sprintf(`, cnonce="%s"`, cnonce)
		}
	}
	if p["algorithm"] != "" {
		out += ", algorithm=" + p["algorithm"]
	}
	if p["opaque"] != "" {
		out += fmt.Sprintf(`, opaque="%s"`, p["opaque"])
	}
	return out
}

// get reads a path with the login. A login the camera refuses is sent once: wrong ones are
// counted by the camera, and lock the account.
func (c *client) get(ctx context.Context, path string) ([]byte, error) {
	for try := 0; ; try++ {
		auth := ""
		if c.challenge != nil {
			auth = c.authorization(path)
		}
		res, body, err := c.do(ctx, path, auth)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusUnauthorized {
			if e := lockState(body); e != nil {
				return nil, e
			}
			hadNone := c.challenge == nil
			if err := c.setChallenge(res); err != nil {
				return nil, err
			}
			// a nonce that is used up says nothing about the password
			if try == 0 && (hadNone || c.loggedIn || strings.EqualFold(c.challenge["stale"], "true")) {
				continue
			}
			return nil, errRefused
		}
		if res.StatusCode != http.StatusOK {
			return nil, statusError{res.StatusCode, string(body)}
		}
		c.loggedIn = true
		return body, nil
	}
}

var (
	reLock   = regexp.MustCompile(`(?i)<lockStatus>\s*lock(ed)?\s*</lockStatus>`)
	reUnlock = regexp.MustCompile(`(?i)<unlockTime>\s*(\d+)\s*</unlockTime>`)
)

// lockState reads Hikvision's notice that the login is locked for this address.
func lockState(body []byte) error {
	if !reLock.Match(body) {
		return nil
	}
	e := lockedError{}
	if m := reUnlock.FindSubmatch(body); m != nil {
		e.seconds, _ = strconv.Atoi(string(m[1]))
	}
	return e
}
